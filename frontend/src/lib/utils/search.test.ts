import { describe, expect, it } from 'vitest';
import { lenientSearchMatch, parseBookIDQuery } from './search';

describe('parseBookIDQuery', () => {
	it('parses bare and explicit book ID queries', () => {
		expect(parseBookIDQuery('10936')).toEqual({ id: 10936, explicit: false });
		expect(parseBookIDQuery('7')).toEqual({ id: 7, explicit: false });
		expect(parseBookIDQuery('#10936')).toEqual({ id: 10936, explicit: true });
		expect(parseBookIDQuery('id:10936')).toEqual({ id: 10936, explicit: true });
		expect(parseBookIDQuery('BOOK: 42')).toEqual({ id: 42, explicit: true });
	});

	it('rejects non-ID or invalid numeric queries', () => {
		expect(parseBookIDQuery('')).toBeNull();
		expect(parseBookIDQuery('0')).toBeNull();
		expect(parseBookIDQuery('#0')).toBeNull();
		expect(parseBookIDQuery('1984 Orwell')).toBeNull();
		expect(parseBookIDQuery('id:abc')).toBeNull();
	});
});

describe('lenientSearchMatch', () => {
	it('matches misspelled stop words against candidate stop words', () => {
		expect(lenientSearchMatch('teh founding', 'The Founding')).toBe(true);
		expect(lenientSearchMatch('teh first law', 'The First Law')).toBe(true);
		expect(lenientSearchMatch('the founding', 'The Founding')).toBe(true);
	});

	it('matches author typos and prefix queries', () => {
		expect(lenientSearchMatch('dan abnet', 'Dan Abnett')).toBe(true);
		expect(lenientSearchMatch('sandrsn', 'Brandon Sanderson')).toBe(true);
	});

	it('avoids false positives from short stop words', () => {
		expect(lenientSearchMatch('cat gate', 'At the Gate')).toBe(false);
		expect(lenientSearchMatch('theory gate', 'At the Gate')).toBe(false);
		expect(lenientSearchMatch('hacking bread', 'Hacking Connected Cars')).toBe(false);
	});
});
