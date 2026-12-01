import { describe, expect, it } from 'vitest'
import { clientFrom, RTORRENT } from './client'

describe('clientFrom', () => {
  it('is rtorrent with everything on when the block is missing', () => {
    expect(clientFrom(undefined)).toBe(RTORRENT)
    expect(clientFrom(null)).toBe(RTORRENT)
    expect(clientFrom({})).toBe(RTORRENT)
    expect(Object.values(RTORRENT.can).every(Boolean)).toBe(true)
  })

  it('takes what the server sent', () => {
    const c = clientFrom({
      kind: 'qbittorrent',
      name: 'qBittorrent',
      can: { mover: false, unstick: false, rutorrentImport: false, disks: false, trackerToggle: false, torrentFile: false, comment: false },
    })
    expect(c.name).toBe('qBittorrent')
    expect(c.can.mover).toBe(false)
  })

  it('treats a capability the server did not name as on', () => {
    const c = clientFrom({ kind: 'qbittorrent', name: 'qBittorrent', can: { mover: false } as never })
    expect(c.can.mover).toBe(false)
    expect(c.can.disks).toBe(true)
  })
})
