import { expect, test } from 'vitest'
import { parse } from './router'

test('parse known and unknown hashes', () => {
  expect(parse('#/login')).toEqual({ name: 'login', params: {} })
  expect(parse('#/jobs/42?x=1')).toEqual({ name: 'jobs', params: { x: '1', id: '42' } })
  expect(parse('')).toEqual({ name: 'printers', params: {} })
  expect(parse('#/bogus')).toEqual({ name: 'printers', params: {} })
  expect(parse('#/account').name).toBe('account')
  expect(parse('#/users').name).toBe('users')
  expect(parse('#/scan?scanner=p1')).toEqual({ name: 'scan', params: { scanner: 'p1' } })
})
