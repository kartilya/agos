// Hooks for tests: set `probe.row` to hear every time a row or card renders,
// `probe.detail` every time the one-torrent screen renders, or `probe.home`
// every time a part of Home ('dial', 'week') renders. Nothing sets them in the app.
export const probe: { row?: (hash: string) => void; detail?: (hash: string) => void; home?: (part: 'dial' | 'week') => void } = {}
