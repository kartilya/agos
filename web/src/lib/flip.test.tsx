import { render } from '@testing-library/react'
import { useRef } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useFlip } from './flip'

// jsdom lays nothing out, so each row's place comes from its order here.
const ROW = 50
function List({ ids, leave }: { ids: string[]; leave?: boolean }) {
  const box = useRef<HTMLDivElement>(null)
  useFlip(box, { leave })
  return (
    <div ref={box}>
      {ids.map((id) => (
        <div key={id} data-hash={id} />
      ))}
    </div>
  )
}
const animate = vi.fn(() => ({ finished: Promise.resolve(), cancel: vi.fn() }))
const proto = HTMLElement.prototype as unknown as { animate?: unknown; getBoundingClientRect: () => DOMRect }
const rect = proto.getBoundingClientRect
function layOut() {
  proto.animate = animate
  proto.getBoundingClientRect = function (this: HTMLElement) {
    const at = [...(this.parentElement?.children ?? [])].indexOf(this)
    return { left: 0, top: at * ROW, right: 100, bottom: at * ROW + ROW, width: 100, height: ROW, x: 0, y: at * ROW, toJSON: () => ({}) }
  }
}
afterEach(() => {
  delete proto.animate
  proto.getBoundingClientRect = rect
  animate.mockClear()
})

describe('useFlip', () => {
  it('slides the rows below a row that left up into its place', () => {
    layOut()
    const { rerender } = render(<List ids={['a', 'b', 'c']} />)
    expect(animate).not.toHaveBeenCalled()
    rerender(<List ids={['a', 'c']} />)
    expect(animate).toHaveBeenCalledTimes(1)
    expect(animate.mock.calls[0]).toEqual([[{ translate: `0px ${ROW}px` }, { translate: '0px 0px' }], expect.anything()])
  })
  it('fades in a row that is new when the others moved for it', () => {
    layOut()
    const { rerender } = render(<List ids={['a', 'b']} />)
    rerender(<List ids={['n', 'a', 'b']} />)
    const frames = animate.mock.calls.map((c) => (c as unknown as [Keyframe[]])[0][0])
    expect(frames.filter((f) => 'translate' in f)).toHaveLength(2)
    expect(frames.filter((f) => 'opacity' in f)).toHaveLength(1)
  })
  it('does nothing when rows only come and go at the end, as when a windowed list scrolls', () => {
    layOut()
    const { rerender } = render(<List ids={['a', 'b']} />)
    rerender(<List ids={['a', 'b', 'c']} />)
    expect(animate).not.toHaveBeenCalled()
  })
  it('does nothing when less motion is asked for', () => {
    layOut()
    const mm = window.matchMedia
    window.matchMedia = ((q: string) => ({ ...mm?.(q), matches: q.includes('prefers-reduced-motion') })) as typeof window.matchMedia
    try {
      const { rerender } = render(<List ids={['a', 'b', 'c']} />)
      rerender(<List ids={['a', 'c']} />)
      expect(animate).not.toHaveBeenCalled()
    } finally {
      window.matchMedia = mm
    }
  })
  it('fades a copy of a row that left, when the list asks for it, and takes the copy away', async () => {
    layOut()
    const { rerender, container } = render(<List ids={['a', 'b']} leave />)
    rerender(<List ids={['a']} leave />)
    const ghost = container.querySelector('[aria-hidden="true"]') as HTMLElement
    expect(ghost).toBeTruthy()
    expect(ghost.dataset.hash).toBeUndefined()
    expect(ghost.style.top).toBe(`${ROW}px`)
    expect(animate.mock.calls.map((c) => (c as unknown as [Keyframe[]])[0][1])).toEqual([{ opacity: 0, scale: 0.97 }])
    await Promise.resolve()
    await Promise.resolve()
    expect(container.querySelector('[aria-hidden="true"]')).toBeNull()
  })
  it('leaves no copy when the list did not ask, or when many rows go at once', () => {
    layOut()
    const plain = render(<List ids={['a', 'b']} />)
    plain.rerender(<List ids={['a']} />)
    expect(plain.container.querySelector('[aria-hidden="true"]')).toBeNull()
    const cut = render(<List ids={['a', 'b', 'c', 'd', 'e']} leave />)
    cut.rerender(<List ids={['a']} leave />)
    expect(cut.container.querySelector('[aria-hidden="true"]')).toBeNull()
    expect(animate).not.toHaveBeenCalled()
  })
})
