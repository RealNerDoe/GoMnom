// SPDX-License-Identifier: MPL-2.0

/** The file name from a Content-Disposition header, or a fallback. */
export function fileName(disposition: string | null, fallback: string): string {
  const m = disposition?.match(/filename="([^"]+)"/)
  return m?.[1] ?? fallback
}

/** Offers JSON data as a file download. */
export function downloadJSON(data: unknown, name: string): void {
  const url = URL.createObjectURL(new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' }))
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.append(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
