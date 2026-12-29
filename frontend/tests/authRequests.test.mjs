import { test } from 'node:test'
import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { authFailure, refreshSession } from '../src/contexts/authRequests.ts'

function limited() {
  return Response.json({ error: 'rate limit exceeded' }, {
    status: 429, headers: { 'Retry-After': '6' },
  })
}

test('login and registration explain the rate limit instead of blaming credentials', async () => {
  for (const fallback of ['Invalid credentials', 'Registration failed']) {
    assert.equal((await authFailure(limited(), fallback)).message,
      'Too many attempts. Try again in 6 seconds.')
  }
  const denied = Response.json({ error: 'Account unavailable' }, { status: 403 })
  assert.equal((await authFailure(denied, 'Login failed')).message, 'Account unavailable')
})

test('refresh remains pending until Retry-After, including repeated limits', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  let count = 0
  t.mock.method(globalThis, 'fetch', async () => ++count <= 2 ? limited() : Response.json({ token: 'updated' }))
  const pending = refreshSession(new AbortController().signal)
  for (const expected of [1, 2]) {
    await setImmediate()
    t.mock.timers.tick(5999)
    await setImmediate()
    assert.equal(count, expected)
    t.mock.timers.tick(1)
  }
  assert.equal(await pending, 'updated')
  assert.equal(count, 3)
})

test('signing out cancels an outstanding retry', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const request = t.mock.method(globalThis, 'fetch', async () => limited())
  const controller = new AbortController()
  const pending = refreshSession(controller.signal)
  await setImmediate()
  controller.abort()
  await assert.rejects(pending, { name: 'AbortError' })
  t.mock.timers.tick(60000)
  assert.equal(request.mock.callCount(), 1)
})

test('a rejected session still fails immediately', async t => {
  t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 401 }))
  await assert.rejects(refreshSession(new AbortController().signal), /Refresh failed/)
})
