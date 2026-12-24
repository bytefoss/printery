import { writable } from 'svelte/store'

export type RouteName = 'setup' | 'login' | 'printers' | 'print' | 'scan' | 'jobs' | 'users' | 'account'
export type Route = { name: RouteName; params: Record<string, string> }

const names: RouteName[] = ['setup', 'login', 'printers', 'print', 'scan', 'jobs', 'users', 'account']

// "#/jobs/42?x=1" -> {name:'jobs', params:{id:'42', x:'1'}}; unknown -> printers
export function parse(hash: string): Route {
  const [path, query = ''] = hash.replace(/^#\/?/, '').split('?')
  const [name, id] = path.split('/')
  const params: Record<string, string> = Object.fromEntries(new URLSearchParams(query))
  if (id) params.id = id
  return { name: names.find((n) => n === name) ?? 'printers', params }
}

export const route = writable<Route>(parse(location.hash))
addEventListener('hashchange', () => route.set(parse(location.hash)))

export const go = (name: RouteName) => {
  location.hash = '#/' + name
}
