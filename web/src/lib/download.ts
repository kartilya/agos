// Saving a file the server sends. A plain link would save the server's error
// message as the file when it refuses, so the file is fetched first.
import { ApiError, signedOut } from './api'
import { withBase } from './base'

/** A name safe to save under on any system. */
export function fileName(name: string, ext: string): string {
  // eslint-disable-next-line no-control-regex
  const clean = name.replace(/[\u0000-\u001f\u007f/\\:*?"<>|]/g, '_').trim()
  return `${clean || 'torrent'}${ext}`
}

/** Fetch `path` and hand it to the browser to save as `name`. Throws ApiError with the server's reason. */
export async function saveFile(path: string, name: string): Promise<void> {
  let res: Response
  try {
    res = await fetch(withBase(path), { headers: { 'X-Agos': '1' }, credentials: 'same-origin' })
  } catch {
    throw new ApiError(0, "Couldn't reach Agos. Check the connection and try again.")
  }
  if (!res.ok) {
    if (res.status === 401) signedOut()
    let msg: string | undefined
    try {
      msg = ((await res.json()) as { error?: string } | null)?.error
    } catch {
      // not JSON
    }
    throw new ApiError(res.status, msg ?? 'Something went wrong.')
  }
  const url = URL.createObjectURL(await res.blob())
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.append(a)
  a.click()
  a.remove()
  // After the browser has taken the link.
  setTimeout(() => URL.revokeObjectURL(url), 10_000)
}
