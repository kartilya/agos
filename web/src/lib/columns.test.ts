import { act, renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'
import { COLUMNS, COLUMNS_KEY, DEFAULT_COLUMNS, shownColumns, tableWidth, useColumns } from './columns'
import { SORT_LABELS } from './filter'

beforeEach(() => localStorage.clear())

describe('columns', () => {
  it('has one column for every sort, so anything shown can be sorted by', () => {
    expect(COLUMNS.map((c) => c.key).sort()).toEqual(Object.keys(SORT_LABELS).sort())
  })
  it('starts with the columns the table always had', () => {
    expect(DEFAULT_COLUMNS).toEqual(['label', 'size', 'ratio', 'added'])
    expect(shownColumns(DEFAULT_COLUMNS).map((c) => c.key)).toEqual(['name', 'label', 'status', 'progress', 'size', 'ratio', 'added'])
  })
  it('keeps name, status and progress whatever is chosen, in table order', () => {
    expect(shownColumns([]).map((c) => c.key)).toEqual(['name', 'status', 'progress'])
    expect(shownColumns(['tracker', 'down']).map((c) => c.key)).toEqual(['name', 'status', 'progress', 'down', 'tracker'])
  })
  it('asks for more room as columns are added', () => {
    expect(tableWidth(shownColumns(['folder']))).toBe(tableWidth(shownColumns([])) + 190)
  })
  it('remembers the choice, in table order, and ignores names it does not know', () => {
    const { result, unmount } = renderHook(() => useColumns())
    act(() => result.current[1](['tracker', 'size']))
    expect(result.current[0]).toEqual(['size', 'tracker'])
    expect(JSON.parse(localStorage.getItem(COLUMNS_KEY)!)).toEqual(['size', 'tracker'])
    unmount()
    localStorage.setItem(COLUMNS_KEY, JSON.stringify(['up', 'name', 'bogus']))
    expect(renderHook(() => useColumns()).result.current[0]).toEqual(['up'])
    localStorage.setItem(COLUMNS_KEY, 'not json')
    expect(renderHook(() => useColumns()).result.current[0]).toEqual(DEFAULT_COLUMNS)
  })
})
