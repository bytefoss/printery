import { afterEach, expect, test, vi } from 'vitest'
import { mount, unmount, tick } from 'svelte'
import AddPrinterDialog from './AddPrinterDialog.svelte'

const reply = (status: number, body: unknown) => new Response(JSON.stringify(body), { status })
let app: ReturnType<typeof mount> | undefined
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

function open(name = '') {
  const onadded = vi.fn()
  app = mount(AddPrinterDialog, {
    target: document.body,
    props: { uri: 'ipp://10.0.0.5/ipp/print', host: '10.0.0.5', name, onadded, onclose: vi.fn() },
  })
  return onadded
}
const q = <T extends Element>(s: string) => document.body.querySelector(s) as T

test('add disabled until name entered', async () => {
  open()
  const add = q<HTMLButtonElement>('button[type=submit]')
  expect(add.disabled).toBe(true)
  const input = q<HTMLInputElement>('input')
  input.value = '  '
  input.dispatchEvent(new Event('input', { bubbles: true }))
  await tick()
  expect(add.disabled).toBe(true)
  input.value = 'Office'
  input.dispatchEvent(new Event('input', { bubbles: true }))
  await tick()
  expect(add.disabled).toBe(false)
})

test('shows unreachable message on 502', async () => {
  const f = vi.fn().mockResolvedValue(reply(502, { error: 'printer unreachable' }))
  vi.stubGlobal('fetch', f)
  const onadded = open('Office')
  q<HTMLFormElement>('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  await vi.waitFor(() => expect(q('[role=alert]')).toBeTruthy())
  expect(q('[role=alert]').textContent).toBe(
    "Couldn't reach the printer at 10.0.0.5. Check it's on and on the same network.",
  )
  expect(JSON.parse(f.mock.calls[0][1].body)).toEqual({ name: 'Office', uri: 'ipp://10.0.0.5/ipp/print' })
  expect(onadded).not.toHaveBeenCalled()
})

test('a vendor PPD goes along as multipart', async () => {
  const f = vi.fn().mockResolvedValue(reply(201, {}))
  vi.stubGlobal('fetch', f)
  const onadded = open('Old laser')
  const ppd = q<HTMLInputElement>('#add-ppd')
  expect(ppd.accept).toBe('.ppd')
  Object.defineProperty(ppd, 'files', { value: [new File(['*PPD-Adobe: "4.3"'], 'old.ppd')] })
  ppd.dispatchEvent(new Event('change', { bubbles: true }))
  await tick()
  q<HTMLFormElement>('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  await vi.waitFor(() => expect(onadded).toHaveBeenCalled())
  const body = f.mock.calls[0][1].body as FormData
  expect(body.get('name')).toBe('Old laser')
  expect(body.get('uri')).toBe('ipp://10.0.0.5/ipp/print')
  expect(body.get('ppd')).toBeInstanceOf(File)
})

test('the scanner goes along with a vendor PPD too', async () => {
  const f = vi.fn().mockResolvedValue(reply(201, {}))
  vi.stubGlobal('fetch', f)
  const onadded = vi.fn()
  app = mount(AddPrinterDialog, { target: document.body, props: {
    uri: 'ipp://10.0.0.5/ipp/print', scanUri: 'http://10.0.0.5/eSCL', host: '10.0.0.5', name: 'Old MFP', onadded, onclose: vi.fn() } })
  const ppd = q<HTMLInputElement>('#add-ppd')
  Object.defineProperty(ppd, 'files', { value: [new File(['x'], 'old.ppd')] })
  ppd.dispatchEvent(new Event('change', { bubbles: true }))
  await tick()
  q<HTMLFormElement>('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  await vi.waitFor(() => expect(onadded).toHaveBeenCalled())
  expect((f.mock.calls[0][1].body as FormData).get('scan_uri')).toBe('http://10.0.0.5/eSCL')
})

test.each([
  [502, 'x', "Couldn't reach the scanner at 10.0.0.5. Check it's on and on the same network."],
  [409, 'x', 'That scanner is already added.'],
])('a scanner that fails with %s says so', async (status, error, text) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(reply(status, { error })))
  app = mount(AddPrinterDialog, { target: document.body, props: { uri: '', scanUri: 'http://10.0.0.5/eSCL', host: '10.0.0.5', name: 'S', onadded: vi.fn(), onclose: vi.fn() } })
  q<HTMLFormElement>('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  await vi.waitFor(() => expect(q('[role=alert]')?.textContent).toBe(text))
})
