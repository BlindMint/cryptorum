import { tokenizeSpeedTextWasm, type SpeedParagraphRange } from './blood-wasm';

export interface ProcessedWord {
	text: string;
}

export interface SpeedReaderTextBundle {
	words: ProcessedWord[];
	paragraphs: SpeedParagraphRange[];
	fingerprint: string;
	engine: 'blood-wasm' | 'js';
}

export function isSentenceEnding(word: string): boolean {
	const stripped = word.trim().replace(/["'”’»›)\]]+$/g, '');
	return (
		stripped.endsWith('.') ||
		stripped.endsWith('!') ||
		stripped.endsWith('?') ||
		stripped.endsWith(';') ||
		stripped.endsWith(':') ||
		stripped.endsWith('…')
	);
}

export function computeSpeedTextFingerprint(words: ProcessedWord[]): string {
	const sample = [...words.slice(0, 24), ...words.slice(-24)]
		.map((word) => word.text)
		.join('\u001f');
	let hash = 2166136261;
	for (let index = 0; index < sample.length; index++) {
		hash ^= sample.charCodeAt(index);
		hash = Math.imul(hash, 16777619);
	}
	return (hash >>> 0).toString(16);
}

function cleanWordFallback(word: string): string {
	let result = '';
	for (const char of word) {
		const cp = char.codePointAt(0) ?? 0;
		if (
			cp < 0x20 ||
			(cp >= 0x7f && cp <= 0x9f) ||
			cp === 0xad ||
			cp === 0x200b ||
			cp === 0x200c ||
			cp === 0x200d ||
			cp === 0xfeff
		) {
			continue;
		}
		result += char;
	}
	return result;
}

export function buildSpeedParagraphs(ws: ProcessedWord[]): SpeedParagraphRange[] {
	const MIN_WORDS = 45;
	const MAX_WORDS = 100;
	const result: SpeedParagraphRange[] = [];
	let paraStart = 0;

	for (let i = 0; i < ws.length; i++) {
		const count = i - paraStart + 1;
		if ((isSentenceEnding(ws[i].text) && count >= MIN_WORDS) || count >= MAX_WORDS) {
			result.push({ start: paraStart, end: i + 1 });
			paraStart = i + 1;
		}
	}
	if (paraStart < ws.length) {
		result.push({ start: paraStart, end: ws.length });
	}
	return result;
}

export function processSpeedReaderTextFallback(text: string): SpeedReaderTextBundle {
	const rawWords = text.trim().split(/\s+/);
	const words: ProcessedWord[] = [];
	for (const rawWord of rawWords) {
		if (!rawWord) continue;
		const clean = cleanWordFallback(rawWord);
		if (clean.length > 0) {
			words.push({ text: clean });
		}
	}
	return {
		words,
		paragraphs: buildSpeedParagraphs(words),
		fingerprint: computeSpeedTextFingerprint(words),
		engine: 'js'
	};
}

export async function processSpeedReaderTextAsync(text: string): Promise<SpeedReaderTextBundle> {
	const wasmResult = await tokenizeSpeedTextWasm(text);
	if (wasmResult) {
		return {
			words: wasmResult.words,
			paragraphs: wasmResult.paragraphs,
			fingerprint: wasmResult.fingerprint,
			engine: 'blood-wasm'
		};
	}
	return processSpeedReaderTextFallback(text);
}
