import { describe, expect, it } from 'vitest';
import { normalizeAuthorName } from './metadata-edit';

describe('normalizeAuthorName', () => {
	it('preserves generational suffixes without inverting names', () => {
		expect(normalizeAuthorName('Martin Luther King, Jr.')).toBe('Martin Luther King, Jr.');
		expect(normalizeAuthorName('John Smith, Sr.')).toBe('John Smith, Sr.');
		expect(normalizeAuthorName('John Smith, III')).toBe('John Smith, III');
		expect(normalizeAuthorName('John Smith Jr')).toBe('John Smith, Jr.');
		expect(normalizeAuthorName('Sr. Mary Catherine')).toBe('Sr. Mary Catherine');
	});

	it('preserves organizational acronyms while still formatting author initials', () => {
		expect(normalizeAuthorName('MIT Press')).toBe('MIT Press');
		expect(normalizeAuthorName('DC Comics')).toBe('DC Comics');
		expect(normalizeAuthorName('BBC')).toBe('BBC');
		expect(normalizeAuthorName('JRR Tolkien')).toBe('J. R. R. Tolkien');
		expect(normalizeAuthorName('JP Cooper')).toBe('J. P. Cooper');
	});
});
