// SPDX-License-Identifier: MPL-2.0
import { describe, expect, it } from 'vitest'
import { editableAmount, editableMinor, formatAmount, formatCents, formatMinor, parseMinor, parseRat, shoppingQuantity } from '@/lib/amount'

describe('amounts', () => {
  it('parses and reduces exact amounts', () => {
    expect(parseRat('6/4')).toEqual({ num: 3n, den: 2n })
    expect(parseRat('250')).toEqual({ num: 250n, den: 1n })
    expect(parseRat('1/0')).toBeNull()
    expect(parseRat('abc')).toBeNull()
  })

  it('formats kitchen fractions and decimals', () => {
    expect(formatAmount('3/2')).toBe('1 ½')
    expect(formatAmount('1/3')).toBe('⅓')
    expect(formatAmount('9/4')).toBe('2 ¼')
    expect(formatAmount('375')).toBe('375')
    expect(formatAmount('3/20')).toBe('0,15')
    expect(formatAmount('3/20', 'en')).toBe('0.15')
    expect(formatAmount('125/3')).toBe('41 ⅔')
    expect(formatAmount('125/7')).toBe('17,9')
    expect(formatAmount(undefined)).toBe('')
    expect(formatAmount('625/2', 'de', 'g')).toBe('312,5')
    expect(formatAmount('3/2', 'de', 'tbsp')).toBe('1 ½')
  })

  it('keeps amounts exact for editing', () => {
    expect(editableAmount('3/2')).toBe('1 ½')
    expect(editableAmount('3/20')).toBe('0.15')
    expect(editableAmount('125/7')).toBe('17 6/7')
    expect(editableAmount('1/7')).toBe('1/7')
    expect(editableAmount('250')).toBe('250')
  })

  it('formats euro cents', () => {
    expect(formatCents(57).replace(/\s/g, ' ')).toBe('0,57 €')
    expect(formatCents(1299, 'en')).toBe('€12.99')
  })

  it('formats and parses amounts in the smallest unit of any currency', () => {
    expect(formatMinor(1299, 'USD', 'en')).toBe('$12.99')
    expect(formatMinor(299, 'JPY', 'en')).toBe('¥299')
    expect(formatMinor(1234, 'KWD', 'en').replace(/\s/g, ' ')).toBe('KWD 1.234')
    expect(parseMinor('2,99')).toBe(299)
    expect(parseMinor('2.5')).toBe(250)
    expect(parseMinor('300', 'JPY')).toBe(300)
    expect(parseMinor('1.234', 'KWD')).toBe(1234)
    expect(parseMinor('abc')).toBeNaN()
    expect(editableMinor(299)).toBe('2.99')
    expect(editableMinor(300, 'JPY')).toBe('300')
  })

  it('rounds shopping quantities up to whole grams and switches to kg', () => {
    expect(shoppingQuantity('1000/3', 'g')).toEqual({ amount: '334', unit: 'g' })
    expect(shoppingQuantity('1250', 'g')).toEqual({ amount: '1,25', unit: 'kg' })
    expect(shoppingQuantity('1500', 'ml', 'en')).toEqual({ amount: '1.5', unit: 'l' })
    expect(shoppingQuantity('3/2', 'piece')).toEqual({ amount: '1 ½', unit: 'piece' })
  })
})
