export function duration(seconds: number) {
  const parts = [Math.floor(seconds / 60) % 60, seconds % 60]
  if (seconds >= 3600) parts.unshift(Math.floor(seconds / 3600))
  return parts.map(x => String(x).padStart(2, '0')).join(':')
}

export function remainingTime(ms: number) {
  return ms > 0 && Number.isFinite(ms) ? duration(Math.ceil(ms / 1000)) : '估算中'
}
