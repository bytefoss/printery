package airprint

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// msg builds an IPP message; use its methods in order, then bytes().
type msg struct{ b bytes.Buffer }

func newMsg(op uint16) *msg {
	m := &msg{}
	m.b.Write([]byte{2, 0, byte(op >> 8), byte(op), 0, 0, 0, 42})
	return m
}
func (m *msg) group(tag byte) *msg { m.b.WriteByte(tag); return m }
func (m *msg) val(tag byte, name, v string) *msg {
	m.b.WriteByte(tag)
	binary.Write(&m.b, binary.BigEndian, uint16(len(name)))
	m.b.WriteString(name)
	binary.Write(&m.b, binary.BigEndian, uint16(len(v)))
	m.b.WriteString(v)
	return m
}
func (m *msg) int(name string, n uint32) *msg {
	return m.val(0x21, name, string(binary.BigEndian.AppendUint32(nil, n)))
}

// op starts the operation group with the two attributes every request carries.
func (m *msg) op() *msg {
	return m.group(1).val(0x47, "attributes-charset", "utf-8").val(0x48, "attributes-natural-language", "en-us")
}
func (m *msg) end(data string) []byte { m.group(3); m.b.WriteString(data); return m.b.Bytes() }

func TestReadRequestLeavesDocument(t *testing.T) {
	in := newMsg(opPrintJob).op().val(0x45, "printer-uri", "ipp://h:631/printers/p_ab12cd34").
		val(0x42, "job-name", "Holiday").group(2).int("copies", 2).end("%PDF-1.7 data")
	r := bytes.NewReader(in)
	head, q, err := readRequest(r)
	require.NoError(t, err)
	require.Equal(t, "Holiday", q.Title)
	require.Equal(t, []string{"ipp://h:631/printers/p_ab12cd34"}, q.PrinterURIs)
	require.EqualValues(t, opPrintJob, q.Op)
	require.EqualValues(t, 42, q.ID)
	rest, _ := io.ReadAll(r)
	require.Equal(t, in, append(head, rest...))
}

func TestReadRequestFields(t *testing.T) {
	in := newMsg(opCancelJob).op().val(0x45, "Printer-URI", "a").val(0x45, "", "b").val(0x45, "job-uri", "c").
		int("job-id", 7).val(0x42, "document-name", "doc").end("")
	_, q, err := readRequest(bytes.NewReader(in))
	require.NoError(t, err)
	require.Equal(t, []string{"a", "b"}, q.PrinterURIs) // cupsd ignores case in names, so must we
	require.Equal(t, []string{"c"}, q.JobURIs)
	require.Equal(t, []int{7}, q.JobIDs)
	require.Equal(t, "doc", q.Title)
}

func TestReadRequestRejectsGarbage(t *testing.T) {
	valid := newMsg(opPrintJob).op().val(0x45, "printer-uri", "x").end("")
	big := newMsg(opPrintJob).op()
	for i := 0; i < 3; i++ {
		big.val(0x41, "note", strings.Repeat("x", 30000))
	}
	bad := map[string][]byte{
		"empty": {}, "header only": valid[:8], "too large": big.end(""),
		"no operation group": newMsg(opPrintJob).group(2).int("copies", 1).end(""),
		"extension tag":      newMsg(opPrintJob).op().val(0x7f, "x", "y").end(""),
		"collection":         newMsg(opPrintJob).op().val(0x34, "x", "").end(""),
		"uri as a name":      newMsg(opPrintJob).op().val(0x42, "printer-uri", "x").end(""),
		"job id as text":     newMsg(opCancelJob).op().val(0x41, "job-id", "0007").end(""),
		"zero tag":           newMsg(opPrintJob).op().val(0, "x", "y").end(""),
	}
	for name, b := range bad {
		_, _, err := readRequest(bytes.NewReader(b))
		require.Error(t, err, name)
	}
	for i := range valid { // cut anywhere
		_, _, err := readRequest(bytes.NewReader(valid[:i]))
		require.Error(t, err, i)
	}
}

func TestRewriteResponse(t *testing.T) {
	build := func(uri, uuid string) []byte {
		return newMsg(0).op().group(4).val(0x45, "printer-uri-supported", uri).
			val(0x45, "device-uri", "ipp://10.0.0.5/ipp/print").val(0x45, "printer-uuid", uuid).
			val(0x34, "media-col-default", "").val(0x4a, "", "media-size").val(0x34, "", "").val(0x37, "", "").val(0x37, "", "").
			group(2).int("job-id", 12).end("tail")
	}
	out, id, err := rewriteResponse(build("ipp://localhost/printers/p_ab12cd34", "urn:uuid:old"), "printery-ab12cd34.local:631", UUID("p_ab12cd34"))
	require.NoError(t, err)
	require.Equal(t, 12, id)
	require.Equal(t, build("ipp://printery-ab12cd34.local:631/printers/p_ab12cd34", UUID("p_ab12cd34")), out)

	out, _, err = rewriteResponse(build("http://localhost:631/x", "u"), "h", "u")
	require.NoError(t, err)
	require.Equal(t, build("http://h/x", "u"), out)
	out, _, err = rewriteResponse(build("ipp://localhost.evil/x", "u"), "h", "u")
	require.NoError(t, err)
	require.Equal(t, build("ipp://localhost.evil/x", "u"), out)
	_, _, err = rewriteResponse(out[:40], "h", "u")
	require.Error(t, err)
}

func TestUUID(t *testing.T) {
	require.Regexp(t, `^urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, UUID("p_ab12cd34"))
	require.Equal(t, UUID("p_ab12cd34"), UUID("p_ab12cd34"))
	require.NotEqual(t, UUID("p_ab12cd34"), UUID("p_ab12cd35"))
}
