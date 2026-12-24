// Package airprint re-shares added printers on the LAN: an IPP gateway in front of the
// private cupsd, plus the mDNS records that make iPhones and Macs find it.
package airprint

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// IPP operations the gateway knows (RFC 8011, PWG 5100.x).
const (
	opPrintJob        = 0x0002
	opValidateJob     = 0x0004
	opCreateJob       = 0x0005
	opSendDocument    = 0x0006
	opCancelJob       = 0x0008
	opGetJobAttrs     = 0x0009
	opGetJobs         = 0x000A
	opGetPrinterAttrs = 0x000B
	opCloseJob        = 0x003B
	opIdentifyPrinter = 0x003C

	statusOK           = 0x0000
	statusNotFound     = 0x0406
	statusNotSupported = 0x0501
)

const (
	tagOperation  = 0x01
	tagEnd        = 0x03
	tagInteger    = 0x21
	tagCollection = 0x34
	tagEndColl    = 0x37
	tagMemberName = 0x4a
	tagName       = 0x42
	tagURI        = 0x45
	tagCharset    = 0x47
	tagLanguage   = 0x48
	tagExtension  = 0x7f

	maxHead = 64 << 10
)

var errBadIPP = errors.New("malformed IPP message")

type request struct {
	Version, Op uint16
	ID          uint32
	PrinterURIs []string
	JobURIs     []string
	JobIDs      []int
	Title       string // job-name, else document-name
}

// attrName is what a real client sends. cupsd reads names as C strings, so a NUL would hide one.
var attrName = regexp.MustCompile(`^[A-Za-z0-9._-]*$`)

// readRequest reads the header and all attributes, up to the document, and returns the bytes it
// consumed so the caller can put them back in front of it. It must see the same targets cupsd
// will see, and cupsd searches every group, so a target outside the operation group and anything
// that could be read in two ways is refused, not skipped.
func readRequest(r io.Reader) (head []byte, q request, err error) {
	var buf bytes.Buffer
	in := io.TeeReader(io.LimitReader(r, maxHead), &buf)
	defer func() {
		if err != nil {
			err = fmt.Errorf("%w: %v", errBadIPP, err)
		}
	}()
	var h [9]byte // header plus the first group tag
	if _, err = io.ReadFull(in, h[:]); err != nil {
		return nil, q, err
	}
	q.Version, q.Op, q.ID = binary.BigEndian.Uint16(h[:]), binary.BigEndian.Uint16(h[2:]), binary.BigEndian.Uint32(h[4:])
	if h[8] != tagOperation {
		return nil, q, errors.New("no operation group")
	}
	var name, docName string
	inOp, depth := true, 0 // depth of nested collections
	for {
		var tag [1]byte
		if _, err = io.ReadFull(in, tag[:]); err != nil {
			return nil, q, err
		}
		if tag[0] == 0 || tag[0] == tagExtension || (inOp && tag[0] == tagCollection) || (depth == 0 && tag[0] == tagMemberName) || (depth > 0 && tag[0] < 0x10) {
			return nil, q, fmt.Errorf("unexpected tag %#x", tag[0])
		}
		if tag[0] == tagEnd {
			break
		}
		if tag[0] < 0x10 { // the next group
			inOp, name = false, ""
			continue
		}
		n, v, err := readValue(in)
		if err != nil {
			return nil, q, err
		}
		if !attrName.Match(n) || (depth > 0 && len(n) > 0) {
			return nil, q, fmt.Errorf("unexpected attribute name %q", n)
		}
		switch tag[0] {
		case tagCollection:
			depth++
		case tagEndColl:
			depth--
		}
		if depth < 0 || ((tag[0] == tagCollection || tag[0] == tagEndColl) && len(v) > 0) {
			return nil, q, errors.New("malformed collection")
		}
		if len(n) > 0 {
			name = strings.ToLower(string(n)) // cupsd compares names without case
		}
		if !inOp {
			if name == "printer-uri" || name == "job-uri" || name == "job-id" {
				return nil, q, fmt.Errorf("%s outside the operation group", name)
			}
			continue
		}
		switch {
		case (name == "printer-uri" || name == "job-uri") && tag[0] != tagURI,
			name == "job-id" && (tag[0] != tagInteger || len(v) != 4):
			return nil, q, fmt.Errorf("%s has the wrong type", name)
		case name == "printer-uri":
			q.PrinterURIs = append(q.PrinterURIs, string(v))
		case name == "job-uri":
			q.JobURIs = append(q.JobURIs, string(v))
		case name == "job-id":
			q.JobIDs = append(q.JobIDs, int(int32(binary.BigEndian.Uint32(v))))
		case name == "job-name" && tag[0] == tagName:
			q.Title = string(v)
		case name == "document-name" && tag[0] == tagName:
			docName = string(v)
		}
	}
	if q.Title == "" {
		q.Title = docName
	}
	return buf.Bytes(), q, nil
}

func readValue(r io.Reader) (name, value []byte, err error) {
	if name, err = readSized(r); err == nil {
		value, err = readSized(r)
	}
	return name, value, err
}

func readSized(r io.Reader) ([]byte, error) {
	var l [2]byte
	if _, err := io.ReadFull(r, l[:]); err != nil {
		return nil, err
	}
	b := make([]byte, binary.BigEndian.Uint16(l[:]))
	_, err := io.ReadFull(r, b)
	return b, err
}

var localURI = regexp.MustCompile(`^(ipps?|https?)://localhost(:\d+)?/`)

// rewriteResponse makes cupsd's answer fit the network: URIs on localhost get the host the
// client used, and printer-uuid becomes uuid. It returns the first job-id, or 0.
func rewriteResponse(body []byte, host, uuid string) (out []byte, jobID int, err error) {
	if len(body) < 8 {
		return nil, 0, errBadIPP
	}
	r := bytes.NewReader(body[8:])
	out = append(make([]byte, 0, len(body)+256), body[:8]...)
	name := ""
	for {
		tag, err := r.ReadByte()
		if err != nil || tag == 0 || tag == tagExtension {
			return nil, 0, errBadIPP
		}
		out = append(out, tag)
		if tag == tagEnd {
			break
		}
		if tag < 0x10 {
			continue
		}
		n, v, err := readValue(r)
		if err != nil {
			return nil, 0, errBadIPP
		}
		if len(n) > 0 {
			name = string(n)
		}
		switch {
		case tag == tagURI && name == "printer-uuid":
			v = []byte(uuid)
		case tag == tagURI:
			if m := localURI.FindSubmatchIndex(v); m != nil {
				v = []byte(string(v[m[2]:m[3]]) + "://" + host + string(v[m[1]-1:]))
			}
		case tag == tagInteger && name == "job-id" && jobID == 0 && len(v) == 4:
			jobID = int(int32(binary.BigEndian.Uint32(v)))
		}
		if len(v) > 0xffff {
			return nil, 0, errBadIPP
		}
		out = appendValue(out, n, v)
	}
	return append(out, body[len(body)-r.Len():]...), jobID, nil
}

func appendValue(b, name, v []byte) []byte {
	b = append(binary.BigEndian.AppendUint16(b, uint16(len(name))), name...)
	return append(binary.BigEndian.AppendUint16(b, uint16(len(v))), v...)
}

// reply is a complete IPP answer that carries only a status.
func reply(q request, status uint16) []byte {
	b := binary.BigEndian.AppendUint16(nil, q.Version)
	b = binary.BigEndian.AppendUint16(b, status)
	b = binary.BigEndian.AppendUint32(b, q.ID)
	b = appendValue(append(b, tagOperation, tagCharset), []byte("attributes-charset"), []byte("utf-8"))
	b = appendValue(append(b, tagLanguage), []byte("attributes-natural-language"), []byte("en-us"))
	return append(b, tagEnd)
}

// UUID identifies a shared printer. It must differ from the real printer's own UUID, or
// discovery (ours and the phone's) would merge the two.
func UUID(printerID string) string {
	h := sha256.Sum256([]byte("printery-airprint:" + printerID))
	h[6], h[8] = h[6]&0x0f|0x50, h[8]&0x3f|0x80
	return fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
}
