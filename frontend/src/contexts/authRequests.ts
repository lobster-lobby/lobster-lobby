async function retryDelay(response: Response): Promise<number> {
  const header = response.headers.get('Retry-After')
  const value = header ?? (await response.json().catch(() => null))?.retryAfter
  const seconds = Number(value)
  if (Number.isFinite(seconds) && seconds > 0) return seconds * 1000
  const deadline = header && !Number.isFinite(seconds) ? Date.parse(header) : NaN
  return Number.isFinite(deadline) ? Math.max(1000, deadline - Date.now()) : 60000
}

function waitForRetry(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    signal.throwIfAborted()
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', cancel)
      resolve()
    }, ms)
    function cancel() {
      clearTimeout(timer)
      reject(signal.reason)
    }
    signal.addEventListener('abort', cancel, { once: true })
  })
}

// A busy server has not rejected the session. Only refresh retries automatically.
export async function refreshSession(signal: AbortSignal): Promise<string> {
  for (;;) {
    signal.throwIfAborted()
    const response = await fetch('/api/auth/refresh', {
      method: 'POST',
      credentials: 'include',
      signal,
    })
    if (response.status === 429) {
      await waitForRetry(await retryDelay(response), signal)
      continue
    }
    if (!response.ok) throw new Error('Refresh failed')
    const { token } = await response.json()
    signal.throwIfAborted()
    if (!token) throw new Error('Missing session')
    return token
  }
}

export async function authFailure(response: Response, fallback: string) {
  if (response.status === 429) {
    const seconds = Math.ceil((await retryDelay(response)) / 1000)
    return new Error(`Too many attempts. Try again in ${seconds} ${seconds === 1 ? 'second' : 'seconds'}.`)
  }
  const body = await response.json().catch(() => null)
  return new Error(body?.error || body?.message || fallback)
}
