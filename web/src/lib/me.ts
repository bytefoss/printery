import { request } from './api'

export type Me = {
  user: { id: number; username: string; role: 'admin' | 'user'; isGuest: boolean }
  bypassed: boolean // signed in by being on a trusted network, not by logging in
  quota: { limit: number | null; used: number }
  features?: { office: boolean } // office: the full image converts Office documents
}

export const loadMe = () => request<Me>('GET', '/me')

export const displayName = (u: { username: string; isGuest?: boolean }) =>
  u.isGuest ? 'Guest (trusted network)' : u.username
