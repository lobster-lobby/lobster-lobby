import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { JSDOM } from 'jsdom'
import { act, createElement as element } from 'react'
import { createRoot } from 'react-dom/client'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { createServer } from 'vite'

function token(username) {
  const payload = { username, exp: Math.floor(Date.now() / 1000) + 61 }
  return 'test.' + Buffer.from(JSON.stringify(payload)).toString('base64url') + '.test'
}

test('AuthProvider retries both refresh paths and keeps the user on the current page', async t => {
  const dom = new JSDOM('<div id="root"></div>', { url: 'https://example.test/account' })
  globalThis.window = dom.window
  globalThis.document = window.document
  globalThis.IS_REACT_ACT_ENVIRONMENT = true
  const server = await createServer({
    configFile: false, server: { middlewareMode: true, hmr: false, watch: null },
    optimizeDeps: { noDiscovery: true },
  })
  const root = createRoot(document.getElementById('root'))
  t.after(async () => {
    await act(() => root.unmount())
    await server.close()
    dom.window.close()
    delete globalThis.window
    delete globalThis.document
    delete globalThis.IS_REACT_ACT_ENVIRONMENT
  })
  const { AuthProvider, useAuth } = await server.ssrLoadModule('/src/contexts/AuthContext.tsx')
  const { getAccessToken } = await server.ssrLoadModule('/src/contexts/authTokenStore.ts')
  let session, path
  function Probe() {
    session = useAuth()
    path = useLocation().pathname
    return null
  }

  t.mock.timers.enable({ apis: ['setTimeout'] })
  const limited = () => new Response(null, { status: 429, headers: { 'Retry-After': '2' } })
  const first = token('first')
  const renewed = token('renewed')
  const replies = [limited(), Response.json({ token: first }), limited(), Response.json({ token: renewed })]
  let calls = 0
  window.fetch = async url => {
    if (url === '/api/auth/refresh') return replies[calls++]
    return limited()
  }
  t.mock.method(globalThis, 'fetch', (...args) => window.fetch(...args))
  async function advance(ms) {
    await act(async () => {
      t.mock.timers.tick(ms)
      await setImmediate()
    })
  }
  await act(async () => root.render(element(MemoryRouter, { initialEntries: ['/account'] },
    element(AuthProvider, null, element(Probe)))))
  await advance(1999)
  assert.equal(calls, 1)
  assert.equal(session.isLoading, true)
  await advance(1)
  assert.equal(session.user.username, 'first')
  await advance(5000)
  await advance(1999)
  assert.equal(calls, 3)
  assert.equal(session.isAuthenticated, true)
  assert.equal(getAccessToken(), first)
  assert.equal(path, '/account')
  await advance(1)
  assert.equal(calls, 4)
  assert.equal(session.user.username, 'renewed')
  assert.equal(getAccessToken(), renewed)
  assert.equal(path, '/account')
  for (const submit of [session.login, session.register]) {
    await assert.rejects(submit({}), /Too many attempts. Try again in 2 seconds/)
  }
})
