import { mount } from 'svelte'
import './app.css'
import App from './App.svelte'

mount(App, { target: document.getElementById('app')! })

// The worker needs HTTPS or localhost; without it the app still works, it just can't be installed.
if (import.meta.env.PROD && window.isSecureContext && 'serviceWorker' in navigator) {
  const build = import.meta.url.split('/').pop()!
  navigator.serviceWorker.register('/sw.js?v=' + encodeURIComponent(build)).catch(() => {})
}
