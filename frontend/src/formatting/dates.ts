export type DateFormatStyle = 'long' | 'short' | 'monthYear' | 'dateTime'

const DATE_FORMAT_OPTIONS: Record<DateFormatStyle, Intl.DateTimeFormatOptions> = {
  long: { month: 'long', day: 'numeric', year: 'numeric' },
  short: { month: 'short', day: 'numeric', year: 'numeric' },
  monthYear: { month: 'long', year: 'numeric' },
  dateTime: {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  },
}

/**
 * Converts an ISO or Date-parseable string to a human-readable relative time string
 * (e.g. "just now", "5m ago", "2h ago", "3d ago", "2mo ago", "1y ago").
 */
export function relativeTime(dateStr: string): string {
  const now = Date.now()
  const then = new Date(dateStr).getTime()
  const seconds = Math.floor((now - then) / 1000)

  if (seconds < 60) return 'just now'
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m ago`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours}h ago`
  const days = Math.floor(hours / 24)
  if (days < 30) return `${days}d ago`
  const months = Math.floor(days / 30)
  if (months < 12) return `${months}mo ago`
  return `${Math.floor(months / 12)}y ago`
}

/**
 * Formats an ISO or Date-parseable string into a US English calendar date string.
 */
export function formatDate(dateStr: string, style: DateFormatStyle = 'long'): string {
  return new Date(dateStr).toLocaleDateString('en-US', DATE_FORMAT_OPTIONS[style])
}
