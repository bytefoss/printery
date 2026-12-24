import { afterEach, expect, test } from 'vitest'
import { mount, unmount } from 'svelte'
import Brand from './Brand.svelte'
import logo from '../../public/icons/logo.svg?raw'

const paths = [
  'M52 40 A16 16 0 0 1 68 24 H106 A98 98 0 0 0 204 122 V216 A16 16 0 0 1 188 232 H68 A16 16 0 0 1 52 216 Z',
  'M126 24 H156 A48 48 0 0 0 204 72 V102 A78 78 0 0 1 126 24 Z',
  'M174 24 H204 V54 A30 30 0 0 1 174 24 Z',
]
const drawn = (el: ParentNode) => [...el.querySelectorAll('path')].map((p) => p.getAttribute('d'))

let app: ReturnType<typeof mount> | undefined
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
})

test('shows the decorative mark and the name', () => {
  app = mount(Brand, { target: document.body })
  expect(document.body.querySelector('.brand')!.textContent).toBe('Printery')
  const svg = document.body.querySelector('svg')!
  expect(svg.getAttribute('aria-hidden')).toBe('true')
  expect(svg.getAttribute('fill')).toBe('currentColor')
  expect(drawn(svg)).toEqual(paths)
  expect(svg.getAttribute('viewBox')).toBe('24 24 208 208')
})

test('logo.svg is the same mark and turns white in the dark', () => {
  const svg = new DOMParser().parseFromString(logo, 'image/svg+xml')
  expect(drawn(svg)).toEqual(paths)
  expect(svg.documentElement.getAttribute('viewBox')).toBe('24 24 208 208')
  expect(logo).toMatch(/prefers-color-scheme:\s*dark/)
})
