import { describe, expect, it } from 'vitest';
import { lenientSearchMatch } from './search';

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
