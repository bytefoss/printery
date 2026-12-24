import { afterEach, expect, test } from 'vitest'
import { mount, unmount } from 'svelte'
import Icon from './Icon.svelte'

let app: ReturnType<typeof mount> | undefined
afterEach(() => {
  if (app) unmount(app)
  app = undefined
  document.body.innerHTML = ''
})

test('renders a decorative svg', () => {
  app = mount(Icon, { target: document.body, props: { name: 'printer' } })
  const svgs = document.body.querySelectorAll('svg')
  expect(svgs).toHaveLength(1)
  const svg = svgs[0]
  expect(svg.getAttribute('aria-hidden')).toBe('true')
  expect(svg.getAttribute('focusable')).toBe('false')
  expect(svg.getAttribute('width')).toBe('16')
  expect(svg.getAttribute('height')).toBe('16')
  expect(svg.querySelector('path, rect')).toBeTruthy()
  expect(svg.textContent).toBe('')
})

test('size prop', () => {
  app = mount(Icon, { target: document.body, props: { name: 'list', size: 20 } })
  const svg = document.body.querySelector('svg')!
  expect(svg.getAttribute('width')).toBe('20')
  expect(svg.getAttribute('height')).toBe('20')
})
