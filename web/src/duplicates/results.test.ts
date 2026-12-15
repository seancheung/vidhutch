import { describe, expect, it } from 'vitest'
import { compare } from './results'

const video = (id: number) => ({ id, source_version: 'v1' })
const pair = [video(1), video(2)]
const same = { hash: '0'.repeat(64) }
const different = { hash: '0'.repeat(63) + '1' }

describe('duplicate file verification', () => {
  it('keeps same-sized videos unconfirmed until both versions are verified', () => {
    expect(compare(pair, {}).status).toBe('possible')
    expect(compare(pair, { '1/v1': same, '2/v0': same }).status).toBe('incomplete')
    expect(compare(pair, { '1/v1': same, '2/v1': same }).status).toBe('same')
    expect(compare(pair, { '1/v1': same, '2/v1': different }).status).toBe('different')
  })
  it('separates identical sets and read failures even with the same digest prefix', () => {
    const result = compare([1, 2, 3, 4, 5].map(video), {
      '1/v1': same,
      '2/v1': different,
      '3/v1': { error: 'source_changed' },
      '4/v1': same,
      '5/v1': different,
    })
    expect(result.status).toBe('sets')
    expect(result.failed).toBe(1)
    expect(result.matches.get(same.hash)).toBe(1)
    expect(result.matches.get(different.hash)).toBe(2)
  })
})
