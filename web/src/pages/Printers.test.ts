import { afterEach, expect, test, vi } from 'vitest'
import { mount, unmount, tick } from 'svelte'
import Printers from './Printers.svelte'

const reply = (status: number, body?: unknown) =>
  new Response(status === 204 ? null : JSON.stringify(body), { status })
const printer = { id: 'p_ab12cd34', name: 'Office', uri: 'ipp://h/ipp', host: 'h.local', uuid: '', driver: 'everywhere', defaults: null as unknown,
  capabilities: { make_model: 'Acme X1', sides: ['one-sided', 'two-sided-long-edge'], color_modes: ['color', 'monochrome'], max_copies: 9 } }
const found = [
  { name: 'Hall', host: 'hall.local', port: 631, uuid: '', uri: 'ipp://hall.local/ipp', secure: false, added_as: '' },
  { name: 'Office', host: 'h.local', port: 631, uuid: '', uri: 'ipp://h/ipp', secure: false, added_as: 'p_ab12cd34' },
]
let app: ReturnType<typeof mount> | undefined
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

function setup(isAdmin: boolean, over: (url: string, m: string) => Response | undefined = () => undefined) {
  const f = vi.fn(async (url: string, init: RequestInit) => {
    const m = init.method ?? 'GET'
    const o = over(url, m)
    if (o) return o
    if (url.endsWith('/printers') && m === 'GET') return reply(200, [printer])
    if (url.endsWith('/discovery')) return reply(200, found)
    return reply(204)
  })
  vi.stubGlobal('fetch', f)
  app = mount(Printers, { target: document.body, props: { isAdmin } })
  return f
}
const buttons = () => [...document.body.querySelectorAll('button')].map((b) => b.textContent?.trim())
const btn = (t: string) => [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === t) as HTMLButtonElement

test('remove asks for confirmation before DELETE', async () => {
  const f = setup(true)
  await vi.waitFor(() => expect(btn('Remove')).toBeTruthy())
  btn('Remove').click()
  await tick()
  expect(f.mock.calls.some((c) => c[1].method === 'DELETE')).toBe(false)
  const confirm = document.body.querySelector('dialog[open] button.danger') as HTMLButtonElement
  expect(confirm).toBeTruthy()
  confirm.click()
  await vi.waitFor(() => expect(f.mock.calls.some((c) => c[0] === '/api/v1/printers/p_ab12cd34' && c[1].method === 'DELETE')).toBe(true))
})

test('non-admin sees no add/rename/remove controls', async () => {
  setup(false)
  await vi.waitFor(() => expect(document.body.textContent).toContain('Acme X1'))
  await vi.waitFor(() => expect(document.body.textContent).toContain('Hall'))
  const b = buttons()
  for (const t of ['Rename', 'Remove', 'Add']) expect(b).not.toContain(t)
  expect(document.body.querySelector('input')).toBeNull()
})

test('admin sees Add only for printers not yet added', async () => {
  setup(true)
  await vi.waitFor(() => expect(document.body.textContent).toContain('Hall'))
  expect(buttons().filter((t) => t === 'Add')).toHaveLength(1)
})

const type = async (el: HTMLInputElement, v: string) => {
  el.value = v
  el.dispatchEvent(new Event('input', { bubbles: true }))
  await tick()
}
const submit = (f: Element) => f.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
const calls = (f: ReturnType<typeof setup>, m: string, url: string) => f.mock.calls.filter((c) => c[0] === url && c[1].method === m)

test('discovered printer shows the added printer name, not its id', async () => {
  setup(true)
  await vi.waitFor(() => expect(document.body.textContent).toContain('Added as Office'))
  expect(document.body.textContent).not.toContain('p_ab12cd34')
})

test('added_as with unknown id falls back to Already added', async () => {
  setup(true, (u) => (u.endsWith('/printers') ? reply(200, []) : undefined))
  await vi.waitFor(() => expect(document.body.textContent).toContain('Already added'))
})

test('probe by IP prefills make-model and posts the add', async () => {
  const f = setup(true, (u, m) =>
    u.endsWith('/printers/probe') ? reply(200, { uri: 'ipp://10.0.0.9/ipp/print', capabilities: { make_model: 'Acme Z9' } })
    : u.endsWith('/printers') && m === 'POST' ? reply(201, {}) : undefined)
  await vi.waitFor(() => expect(document.body.querySelector('#host')).toBeTruthy())
  await type(document.body.querySelector('#host') as HTMLInputElement, '10.0.0.9')
  submit(document.body.querySelector('#host')!.closest('form')!)
  await vi.waitFor(() => expect(document.body.querySelector('dialog #add-name')).toBeTruthy())
  const name = document.body.querySelector('#add-name') as HTMLInputElement
  expect(name.value).toBe('Acme Z9')
  submit(name.closest('form')!)
  await vi.waitFor(() => expect(calls(f, 'POST', '/api/v1/printers')).toHaveLength(1))
  expect(JSON.parse(calls(f, 'POST', '/api/v1/printers')[0][1].body as string)).toEqual({ name: 'Acme Z9', uri: 'ipp://10.0.0.9/ipp/print' })
})

test('add from discovery posts that entry and re-runs discovery', async () => {
  const f = setup(true, (u, m) => (u.endsWith('/printers') && m === 'POST' ? reply(201, {}) : undefined))
  await vi.waitFor(() => expect(btn('Add')).toBeTruthy())
  btn('Add').click()
  await vi.waitFor(() => expect(document.body.querySelector('dialog #add-name')).toBeTruthy())
  const name = document.body.querySelector('#add-name') as HTMLInputElement
  expect(name.value).toBe('Hall')
  submit(name.closest('form')!)
  await vi.waitFor(() => expect(calls(f, 'POST', '/api/v1/printers')).toHaveLength(1))
  expect(JSON.parse(calls(f, 'POST', '/api/v1/printers')[0][1].body as string)).toEqual({ name: 'Hall', uri: 'ipp://hall.local/ipp' })
  await vi.waitFor(() => expect(calls(f, 'GET', '/api/v1/discovery')).toHaveLength(2))
})

test('rename sends PATCH and reloads the list', async () => {
  const f = setup(true)
  await vi.waitFor(() => expect(btn('Rename')).toBeTruthy())
  btn('Rename').click()
  await vi.waitFor(() => expect(document.body.querySelector('#rename')).toBeTruthy())
  const input = document.body.querySelector('#rename') as HTMLInputElement
  await type(input, 'Front desk')
  submit(input.closest('form')!)
  await vi.waitFor(() => expect(calls(f, 'PATCH', '/api/v1/printers/p_ab12cd34')).toHaveLength(1))
  expect(JSON.parse(calls(f, 'PATCH', '/api/v1/printers/p_ab12cd34')[0][1].body as string)).toEqual({ name: 'Front desk' })
  await vi.waitFor(() => expect(calls(f, 'GET', '/api/v1/printers')).toHaveLength(2))
})

async function addFails(status: number, error: string) {
  setup(true, (u, m) => (u.endsWith('/printers') && m === 'POST' ? reply(status, { error }) : undefined))
  await vi.waitFor(() => expect(btn('Add')).toBeTruthy())
  btn('Add').click()
  await vi.waitFor(() => expect(document.body.querySelector('#add-name')).toBeTruthy())
  submit(document.body.querySelector('#add-name')!.closest('form')!)
  await vi.waitFor(() => expect(document.body.querySelector('dialog [role=alert]')).toBeTruthy())
  return document.body.querySelector('dialog [role=alert]')!.textContent
}

test('409 shows the duplicate message', async () => {
  expect(await addFails(409, 'duplicate')).toBe('A printer with that address is already added.')
})

test('400 shows the server message', async () => {
  expect(await addFails(400, 'name must be 1-64 characters')).toBe('name must be 1-64 characters')
})

test('printer cards show model and host', async () => {
  setup(false)
  await vi.waitFor(() => expect(document.body.querySelector('li.card')).toBeTruthy())
  const card = [...document.body.querySelectorAll('li.card')].find((li) => li.textContent?.includes('Office'))!
  expect(card.textContent).toContain('Acme X1 · h.local')
})

const idle = { state: 'idle', reasons: [], markers: [{ name: 'Black', level: 60, color: '#000000' }] }

test('each printer shows its status', async () => {
  const f = setup(false, (u) => (u.endsWith('/status') ? reply(200, idle) : undefined))
  await vi.waitFor(() => expect(document.body.textContent).toContain('Idle'))
  expect(calls(f, 'GET', '/api/v1/printers/p_ab12cd34/status')).toHaveLength(1)
  expect(document.body.querySelector('meter')?.getAttribute('aria-label')).toBe('Black 60%')
})

test('user sees status but no settings buttons', async () => {
  setup(false, (u) => (u.endsWith('/status') ? reply(200, idle) : undefined))
  await vi.waitFor(() => expect(document.body.textContent).toContain('Idle'))
  for (const t of ['Defaults', 'Test page', 'Driver']) expect(buttons()).not.toContain(t)
})

const change = async (el: HTMLSelectElement, v: string) => {
  el.value = v
  el.dispatchEvent(new Event('change', { bubbles: true }))
  await tick()
}

test('admin sets defaults', async () => {
  let fail = true
  const f = setup(true, (u, m) => {
    if (u.endsWith('/defaults') && m === 'PUT') return fail ? reply(400, { error: 'unsupported option: sides' }) : reply(200, printer)
  })
  await vi.waitFor(() => expect(btn('Defaults')).toBeTruthy())
  btn('Defaults').click()
  await vi.waitFor(() => expect(document.body.querySelector('dialog[open] #sides')).toBeTruthy())
  expect(document.body.querySelector('dialog #page-ranges')).toBeNull()
  await change(document.body.querySelector('dialog #sides') as HTMLSelectElement, 'two-sided-long-edge')
  submit(document.body.querySelector('dialog #sides')!.closest('form')!)
  await vi.waitFor(() => expect(document.body.querySelector('dialog [role=alert]')?.textContent).toBe('unsupported option: sides'))
  fail = false
  submit(document.body.querySelector('dialog #sides')!.closest('form')!)
  await vi.waitFor(() => expect(calls(f, 'PUT', '/api/v1/printers/p_ab12cd34/defaults')).toHaveLength(2))
  expect(JSON.parse(calls(f, 'PUT', '/api/v1/printers/p_ab12cd34/defaults')[1][1].body as string)).toEqual({ sides: 'two-sided-long-edge' })
})

test('admin prints a test page', async () => {
  const f = setup(true, (u, m) => (u.endsWith('/test-page') && m === 'POST' ? reply(201, [{ id: 1 }]) : undefined))
  await vi.waitFor(() => expect(btn('Test page')).toBeTruthy())
  btn('Test page').click()
  await vi.waitFor(() => expect(document.body.textContent).toContain('Test page sent'))
  expect(calls(f, 'POST', '/api/v1/printers/p_ab12cd34/test-page')).toHaveLength(1)
})

test('admin uploads and removes a PPD', async () => {
  let driver = 'everywhere'
  const f = setup(true, (u, m) => {
    if (u.endsWith('/ppd') && m === 'POST') { driver = 'ppd'; return reply(200, { ...printer, driver }) }
    if (u.endsWith('/ppd') && m === 'DELETE') { driver = 'everywhere'; return reply(200, { ...printer, driver }) }
    if (u.endsWith('/printers') && m === 'GET') return reply(200, [{ ...printer, driver }])
  })
  await vi.waitFor(() => expect(btn('Driver')).toBeTruthy())
  btn('Driver').click()
  await vi.waitFor(() => expect(document.body.querySelector('dialog[open] #ppd')).toBeTruthy())
  const input = document.body.querySelector('#ppd') as HTMLInputElement
  Object.defineProperty(input, 'files', { value: [new File(['*PPD-Adobe: "4.3"'], 'old.ppd')] })
  input.dispatchEvent(new Event('change', { bubbles: true }))
  await tick()
  submit(input.closest('form')!)
  await vi.waitFor(() => expect(calls(f, 'POST', '/api/v1/printers/p_ab12cd34/ppd')).toHaveLength(1))
  const body = calls(f, 'POST', '/api/v1/printers/p_ab12cd34/ppd')[0][1].body as FormData
  expect(body.get('ppd')).toBeInstanceOf(File)
  await vi.waitFor(() => expect(document.body.textContent).toContain('Vendor driver (PPD)'))
  btn('Driver').click()
  await vi.waitFor(() => expect(btn('Remove driver')).toBeTruthy())
  btn('Remove driver').click()
  await vi.waitFor(() => expect(calls(f, 'DELETE', '/api/v1/printers/p_ab12cd34/ppd')).toHaveLength(1))
})

const share = '/api/v1/printers/p_ab12cd34/airprint'
const shareText = "iPhones, iPads and Macs on your network will see this printer and can print to it without logging in. Their jobs don't count toward page quotas."

test('admin shares a printer and stops again', async () => {
  let airprint = false
  const f = setup(true, (u, m) => {
    if (u.endsWith('/airprint') && m === 'PUT') { airprint = !airprint; return reply(200, { ...printer, airprint }) }
    if (u.endsWith('/printers') && m === 'GET') return reply(200, [{ ...printer, airprint }])
  })
  await vi.waitFor(() => expect(btn('AirPrint')).toBeTruthy())
  expect(document.body.textContent).not.toContain('Shared with AirPrint')
  btn('AirPrint').click()
  await vi.waitFor(() => expect(btn('Share on this network')).toBeTruthy())
  expect(document.body.querySelector('dialog')!.textContent).toContain(shareText)
  submit(btn('Share on this network').closest('form')!)
  await vi.waitFor(() => expect(document.body.textContent).toContain('Shared with AirPrint'))
  expect(JSON.parse(calls(f, 'PUT', share)[0][1].body as string)).toEqual({ enabled: true })
  btn('AirPrint').click()
  await vi.waitFor(() => expect(btn('Stop sharing')).toBeTruthy())
  submit(btn('Stop sharing').closest('form')!)
  await vi.waitFor(() => expect(calls(f, 'PUT', share)).toHaveLength(2))
  expect(JSON.parse(calls(f, 'PUT', share)[1][1].body as string)).toEqual({ enabled: false })
})

test('a busy sharing port is explained in the dialog', async () => {
  const text = 'port 631 is already in use on this host (is CUPS running there?); set CUPS_PORT to a free port'
  setup(true, (u) => (u.endsWith('/airprint') ? reply(409, { error: text }) : undefined))
  await vi.waitFor(() => expect(btn('AirPrint')).toBeTruthy())
  btn('AirPrint').click()
  await vi.waitFor(() => expect(btn('Share on this network')).toBeTruthy())
  submit(btn('Share on this network').closest('form')!)
  await vi.waitFor(() => expect(document.body.querySelector('dialog[open] [role=alert]')?.textContent).toBe(text))
})

test('users see that a printer is shared, admins also why it fails', async () => {
  const over = (u: string) => (u.endsWith('/printers') ? reply(200, [{ ...printer, airprint: true, airprint_problem: 'port busy' }]) : undefined)
  setup(false, over)
  await vi.waitFor(() => expect(document.body.textContent).toContain('Shared with AirPrint'))
  expect(buttons()).not.toContain('AirPrint')
  expect(document.body.textContent).not.toContain('port busy')
  unmount(app!)
  setup(true, over)
  await vi.waitFor(() => expect(document.body.querySelector('.card .error')?.textContent).toContain('port busy'))
})

const mfp = { id: 'p_ab12cd34', name: 'Office', host: 'h.local', uri: 'http://h.local/eSCL' }
const desk = { id: 'p_scan0001', name: 'Desk', host: 'desk.local', uri: 'http://desk.local/eSCL' }
const withScanners = (list: unknown[], more: (u: string, m: string) => Response | undefined = () => undefined) =>
  (u: string, m: string) => more(u, m) ?? (u.endsWith('/scanners') && m === 'GET' ? reply(200, list) : undefined)
const card = (text: string) => [...document.body.querySelectorAll('section[aria-labelledby=mine] li.card')].filter((li) => li.textContent?.includes(text))
const links = (el: Element) => [...el.querySelectorAll('a')].map((a) => [a.textContent?.trim(), a.getAttribute('href')])

test('a multifunction device is one card that prints and scans', async () => {
  setup(false, withScanners([mfp]))
  await vi.waitFor(() => expect(links(card('Office')[0])).toEqual([['Print', '#/print?printer=p_ab12cd34'], ['Scan', '#/scan?scanner=p_ab12cd34']]))
  expect(card('Office')).toHaveLength(1)
})

test('a scanner-only device can be renamed and removed, nothing else', async () => {
  const f = setup(true, withScanners([desk]))
  await vi.waitFor(() => expect(card('Desk')).toHaveLength(1))
  const c = card('Desk')[0]
  expect(links(c)).toEqual([['Scan', '#/scan?scanner=p_scan0001']])
  const own = [...c.querySelectorAll('button')]
  expect(own.map((b) => b.textContent?.trim())).toEqual(['Rename', 'Remove'])
  own[1].click()
  await tick()
  expect(document.body.querySelector('dialog')!.textContent).toContain("You won't be able to scan with it. You can add it again later.")
  ;(document.body.querySelector('dialog[open] button.danger') as HTMLButtonElement).click()
  await vi.waitFor(() => expect(calls(f, 'DELETE', '/api/v1/scanners/p_scan0001')).toHaveLength(1))
  await vi.waitFor(() => expect(document.body.querySelector('dialog')).toBeNull())
  ;[...card('Desk')[0].querySelectorAll('button')][0].click()
  await vi.waitFor(() => expect(document.body.querySelector('#rename')).toBeTruthy())
  submit(document.body.querySelector('#rename')!.closest('form')!)
  await vi.waitFor(() => expect(calls(f, 'PATCH', '/api/v1/scanners/p_scan0001')).toHaveLength(1))
})

test('removing a multifunction device says what is lost', async () => {
  setup(true, withScanners([mfp]))
  await vi.waitFor(() => expect(links(card('Office')[0])).toHaveLength(2))
  btn('Remove').click()
  await tick()
  expect(document.body.querySelector('dialog')!.textContent).toContain("You won't be able to print or scan with it. You can add it again later.")
})

const discovered = (f: object) => (u: string, m: string) =>
  u.endsWith('/discovery') ? reply(200, [{ name: 'MFP', host: '10.0.0.8', port: 80, uuid: '', secure: false, added_as: '', uri: '', scan_uri: '', ...f }])
  : m === 'POST' ? reply(201, {}) : undefined

test('a found scanner is added as a scanner', async () => {
  const f = setup(true, withScanners([], discovered({ scan_uri: 'http://10.0.0.8:80/eSCL' })))
  await vi.waitFor(() => expect(btn('Add')).toBeTruthy())
  btn('Add').click()
  await vi.waitFor(() => expect(document.body.querySelector('dialog #add-name')).toBeTruthy())
  expect(document.body.querySelector('dialog')!.textContent).toContain('Add scanner')
  expect(document.body.querySelector('#add-ppd')).toBeNull()
  submit(document.body.querySelector('#add-name')!.closest('form')!)
  await vi.waitFor(() => expect(calls(f, 'POST', '/api/v1/scanners')).toHaveLength(1))
  expect(JSON.parse(calls(f, 'POST', '/api/v1/scanners')[0][1].body as string)).toEqual({ name: 'MFP', uri: 'http://10.0.0.8:80/eSCL' })
  expect(calls(f, 'POST', '/api/v1/printers')).toHaveLength(0)
})

test('a found multifunction device brings its scanner along', async () => {
  const f = setup(true, withScanners([], discovered({ uri: 'ipp://10.0.0.8/ipp/print', scan_uri: 'http://10.0.0.8:80/eSCL' })))
  await vi.waitFor(() => expect(btn('Add')).toBeTruthy())
  btn('Add').click()
  await vi.waitFor(() => expect(document.body.querySelector('dialog #add-name')).toBeTruthy())
  submit(document.body.querySelector('#add-name')!.closest('form')!)
  await vi.waitFor(() => expect(calls(f, 'POST', '/api/v1/printers')).toHaveLength(1))
  expect(JSON.parse(calls(f, 'POST', '/api/v1/printers')[0][1].body as string))
    .toEqual({ name: 'MFP', uri: 'ipp://10.0.0.8/ipp/print', scan_uri: 'http://10.0.0.8:80/eSCL' })
})

test('an address without a printer is asked for a scanner', async () => {
  let scanner = false
  setup(true, withScanners([], (u) =>
    u.endsWith('/printers/probe') ? reply(502, { error: 'x' })
    : u.endsWith('/scanners/probe') ? (scanner ? reply(200, { uri: 'http://10.0.0.9/eSCL', capabilities: { make_model: 'Acme S1' } }) : reply(502, { error: 'x' }))
    : undefined))
  await vi.waitFor(() => expect(document.body.querySelector('#host')).toBeTruthy())
  await type(document.body.querySelector('#host') as HTMLInputElement, '10.0.0.9')
  const form = document.body.querySelector('#host')!.closest('form')!
  submit(form)
  await vi.waitFor(() => expect(form.querySelector('[role=alert]')?.textContent)
    .toBe("No printer or scanner answered at 10.0.0.9. Check it's on and on the same network."))
  scanner = true
  submit(form)
  await vi.waitFor(() => expect((document.body.querySelector('#add-name') as HTMLInputElement)?.value).toBe('Acme S1'))
  expect(document.body.querySelector('#add-ppd')).toBeNull()
})

test('printers still show when the scanners fail to load', async () => {
  setup(false, (u) => (u.endsWith('/scanners') ? reply(500, { error: 'x' }) : undefined))
  await vi.waitFor(() => expect(document.body.querySelector('[role=alert]')?.textContent).toBe("Couldn't load scanners."))
  expect(card('Office')).toHaveLength(1)
})

test('a scanner found by the search appears on its device', async () => {
  let searched = false
  setup(false, (u) => {
    if (u.endsWith('/discovery')) searched = true
    if (u.endsWith('/scanners')) return reply(200, searched ? [mfp] : [])
    return undefined
  })
  await vi.waitFor(() => expect(links(card('Office')[0]).map((l) => l[0])).toEqual(['Print', 'Scan']))
})
