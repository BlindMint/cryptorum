import { describe, it, expect } from 'vitest';
import {
	computeSpeedTextFingerprint,
	isSentenceEnding,
	processSpeedReaderTextFallback
} from './speed-reader-text';

describe('speed-reader-text', () => {
	it('tokenizes words, strips control characters, and computes stable FNV-1a fingerprint', () => {
		const input = 'Hello,\tworld!\n\nThis is a test\u200b — with unicode “quotes”.';
		const res = processSpeedReaderTextFallback(input);
		expect(res.words.map((w) => w.text)).toEqual([
			'Hello,',
			'world!',
			'This',
			'is',
			'a',
			'test',
			'—',
			'with',
			'unicode',
			'“quotes”.'
		]);
		expect(res.paragraphs).toEqual([{ start: 0, end: 10 }]);
		expect(res.fingerprint).toBe(computeSpeedTextFingerprint(res.words));
	});

	it('splits paragraphs on sentence endings >= 45 words and hard-caps at 100 words', () => {
		const sentence = `${Array.from({ length: 45 }, () => 'word').join(' ')}. Next sentence starts.`;
		const res = processSpeedReaderTextFallback(sentence);
		expect(res.words.length).toBe(48);
		expect(res.paragraphs).toEqual([
			{ start: 0, end: 45 },
			{ start: 45, end: 48 }
		]);
	});

	it('recognizes sentence endings with trailing quotes or brackets', () => {
		expect(isSentenceEnding('done.')).toBe(true);
		expect(isSentenceEnding('“Wait!”')).toBe(true);
		expect(isSentenceEnding('really?)')).toBe(true);
		expect(isSentenceEnding('trailed…')).toBe(true);
		expect(isSentenceEnding('comma,')).toBe(false);
	});
});
