import { browser } from '$app/environment';

export interface SpeedParagraphRange {
	start: number;
	end: number;
}

export interface SpeedTokenizeWasmResult {
	words: { text: string }[];
	paragraphs: SpeedParagraphRange[];
	fingerprint: string;
}

export interface CoverCropRect {
	x: number;
	y: number;
	width: number;
	height: number;
}

export interface BloodWasmExports {
	memory: WebAssembly.Memory;
	blood_alloc: (size: number, align: number) => number;
	blood_free: (ptr: number, size: number) => void;
	__wasm_call_ctors?: () => void;
	wasm_version: () => number;
	speed_tokenize: (inPtr: number, inLen: number, outPtr: number, outLen: number) => number;
	cover_smart_crop: (
		rgbaPtr: number,
		rgbaLen: number,
		width: number,
		height: number,
		thresholdX100: number,
		verticalCrop: number,
		horizontalCrop: number,
		smartCrop: number
	) => bigint;
	natural_sort_cmp: (aPtr: number, aLen: number, bPtr: number, bLen: number) => number;
	natural_sort_indices?: (candPtr: number, candLen: number, outPtr: number, outLen: number) => number;
	fuzzy_filter_batch?: (
		queryPtr: number,
		queryLen: number,
		candPtr: number,
		candLen: number,
		outPtr: number,
		outLen: number
	) => number;
}

const SPEED_MAGIC = 0x43525352;
const SPEED_OVERFLOW = 0xffffffff;
const UNIT_SEP = '\u001f';
const NON_ASCII_RE = /[^\x00-\x7f]/;
const encoder = new TextEncoder();
const decoder = new TextDecoder();

let wasmPromise: Promise<BloodWasmExports | null> | null = null;
let loadedWasmExports: BloodWasmExports | null = null;

export function getLoadedBloodWasm(): BloodWasmExports | null {
	return loadedWasmExports;
}

function initExports(instance: WebAssembly.Instance): BloodWasmExports | null {
	const raw = instance.exports as unknown as Partial<BloodWasmExports>;
	if (
		!raw.memory ||
		typeof raw.blood_alloc !== 'function' ||
		typeof raw.blood_free !== 'function' ||
		typeof raw.wasm_version !== 'function' ||
		typeof raw.speed_tokenize !== 'function'
	) {
		return null;
	}
	if (typeof raw.__wasm_call_ctors === 'function') {
		raw.__wasm_call_ctors();
	}
	if ((raw.wasm_version() >>> 0) !== 1) {
		return null;
	}
	return raw as BloodWasmExports;
}

export async function loadBloodWasmFromBytes(bytes: BufferSource): Promise<BloodWasmExports | null> {
	try {
		const { instance } = await WebAssembly.instantiate(bytes, {});
		return initExports(instance);
	} catch {
		return null;
	}
}

export function loadBloodWasm(): Promise<BloodWasmExports | null> {
	if (!browser || typeof WebAssembly === 'undefined') {
		return Promise.resolve(null);
	}
	if (wasmPromise) return wasmPromise;

	wasmPromise = (async () => {
		try {
			const response = await fetch('/wasm/cryptorum_wasm.wasm');
			if (!response.ok) return null;
			if (typeof WebAssembly.instantiateStreaming === 'function') {
				try {
					const { instance } = await WebAssembly.instantiateStreaming(response.clone(), {});
					loadedWasmExports = initExports(instance);
					return loadedWasmExports;
				} catch {
					// Fall back to ArrayBuffer instantiation if MIME type header isn't application/wasm.
				}
			}
			const bytes = await response.arrayBuffer();
			loadedWasmExports = await loadBloodWasmFromBytes(bytes);
			return loadedWasmExports;
		} catch {
			return null;
		}
	})();

	return wasmPromise;
}

export function tokenizeSpeedTextWithExports(
	exports: BloodWasmExports,
	text: string
): SpeedTokenizeWasmResult | null {
	const inputBytes = encoder.encode(text);
	const inLen = inputBytes.byteLength;
	const inPtr = inLen > 0 ? exports.blood_alloc(inLen, 16) >>> 0 : 0;
	if (inLen > 0 && inPtr === 0) return null;

	let outCap = Math.max(256, inLen * 2 + 1024);
	let outPtr = exports.blood_alloc(outCap, 16) >>> 0;
	if (outPtr === 0) {
		if (inPtr !== 0) exports.blood_free(inPtr, inLen);
		return null;
	}

	try {
		if (inLen > 0) {
			new Uint8Array(exports.memory.buffer, inPtr, inLen).set(inputBytes);
		}

		let written = exports.speed_tokenize(inPtr, inLen, outPtr, outCap) >>> 0;
		if (written === SPEED_OVERFLOW) {
			exports.blood_free(outPtr, outCap);
			outCap = outCap * 2 + 4096;
			outPtr = exports.blood_alloc(outCap, 16) >>> 0;
			if (outPtr === 0) return null;
			written = exports.speed_tokenize(inPtr, inLen, outPtr, outCap) >>> 0;
			if (written === SPEED_OVERFLOW) return null;
		}
		if (written < 20) return null;

		const view = new DataView(exports.memory.buffer, outPtr, written);
		if (view.getUint32(0, true) !== SPEED_MAGIC) return null;

		const wordCount = view.getUint32(4, true);
		const paraCount = view.getUint32(8, true);
		const fingerprintNum = view.getUint32(12, true);
		const wordsByteLen = view.getUint32(16, true);
		if (20 + wordsByteLen + paraCount * 8 > written) return null;

		const wordsSlice = new Uint8Array(exports.memory.buffer, outPtr + 20, wordsByteLen);
		const rawWords = wordsByteLen > 0 ? decoder.decode(wordsSlice).split('\u001f') : [];
		const words = new Array<{ text: string }>(wordCount);
		for (let i = 0; i < wordCount && i < rawWords.length; i++) {
			words[i] = { text: rawWords[i] };
		}

		const paragraphs: SpeedParagraphRange[] = new Array(paraCount);
		const paraOffset = 20 + wordsByteLen;
		for (let i = 0; i < paraCount; i++) {
			paragraphs[i] = {
				start: view.getUint32(paraOffset + i * 8, true),
				end: view.getUint32(paraOffset + i * 8 + 4, true)
			};
		}

		return {
			words,
			paragraphs,
			fingerprint: (fingerprintNum >>> 0).toString(16)
		};
	} finally {
		if (inPtr !== 0) exports.blood_free(inPtr, inLen);
		if (outPtr !== 0) exports.blood_free(outPtr, outCap);
	}
}

export async function tokenizeSpeedTextWasm(text: string): Promise<SpeedTokenizeWasmResult | null> {
	const exports = await loadBloodWasm();
	if (!exports) return null;
	return tokenizeSpeedTextWithExports(exports, text);
}

export function estimateCoverSmartCropWithExports(
	exports: BloodWasmExports,
	rgba: Uint8ClampedArray | Uint8Array,
	width: number,
	height: number,
	options: {
		aspectRatioThreshold?: number;
		verticalCropping?: boolean;
		horizontalCropping?: boolean;
		smartCropping?: boolean;
	} = {}
): CoverCropRect | null {
	if (typeof exports.cover_smart_crop !== 'function') return null;
	const len = rgba.byteLength;
	const ptr = exports.blood_alloc(len, 16) >>> 0;
	if (ptr === 0) return null;

	try {
		new Uint8Array(exports.memory.buffer, ptr, len).set(rgba);
		const thresholdX100 = Math.round((options.aspectRatioThreshold ?? 2.5) * 100);
		const packed = exports.cover_smart_crop(
			ptr,
			len,
			width >>> 0,
			height >>> 0,
			thresholdX100 >>> 0,
			options.verticalCropping === false ? 0 : 1,
			options.horizontalCropping === false ? 0 : 1,
			options.smartCropping === false ? 0 : 1
		);
		return {
			x: Number(packed & 0xffffn),
			y: Number((packed >> 16n) & 0xffffn),
			width: Number((packed >> 32n) & 0xffffn),
			height: Number((packed >> 48n) & 0xffffn)
		};
	} finally {
		exports.blood_free(ptr, len);
	}
}

export async function estimateCoverSmartCropWasm(
	rgba: Uint8ClampedArray | Uint8Array,
	width: number,
	height: number,
	options: {
		aspectRatioThreshold?: number;
		verticalCropping?: boolean;
		horizontalCropping?: boolean;
		smartCropping?: boolean;
	} = {}
): Promise<CoverCropRect | null> {
	const exports = await loadBloodWasm();
	if (!exports) return null;
	return estimateCoverSmartCropWithExports(exports, rgba, width, height, options);
}

/**
 * Batch lenient/fuzzy filter powered by Blood WASM (`fuzzy_filter_batch`).
 * Returns matching 0-based indices into `labels`, or `null` if unavailable/incompatible.
 */
export function fuzzyFilterIndicesWithExports(
	exports: BloodWasmExports,
	query: string,
	labels: string[]
): number[] | null {
	if (typeof exports.fuzzy_filter_batch !== 'function') return null;
	if (labels.length === 0) return [];
	for (let i = 0; i < labels.length; i++) {
		if (labels[i].includes(UNIT_SEP)) return null;
	}

	const queryBytes = encoder.encode(query);
	const candBytes = encoder.encode(labels.join(UNIT_SEP));
	const qLen = queryBytes.byteLength;
	const cLen = candBytes.byteLength;
	const outLen = labels.length * 4;

	const qPtr = qLen > 0 ? exports.blood_alloc(qLen, 16) >>> 0 : 0;
	if (qLen > 0 && qPtr === 0) return null;
	const cPtr = cLen > 0 ? exports.blood_alloc(cLen, 16) >>> 0 : 0;
	if (cLen > 0 && cPtr === 0) {
		if (qPtr !== 0) exports.blood_free(qPtr, qLen);
		return null;
	}
	const outPtr = exports.blood_alloc(outLen, 16) >>> 0;
	if (outPtr === 0) {
		if (qPtr !== 0) exports.blood_free(qPtr, qLen);
		if (cPtr !== 0) exports.blood_free(cPtr, cLen);
		return null;
	}

	try {
		if (qLen > 0) new Uint8Array(exports.memory.buffer, qPtr, qLen).set(queryBytes);
		if (cLen > 0) new Uint8Array(exports.memory.buffer, cPtr, cLen).set(candBytes);

		const matched = exports.fuzzy_filter_batch(qPtr, qLen, cPtr, cLen, outPtr, outLen) >>> 0;
		if (matched === SPEED_OVERFLOW || matched > labels.length) return null;

		const view = new DataView(exports.memory.buffer, outPtr, matched * 4);
		const result = new Array<number>(matched);
		for (let i = 0; i < matched; i++) {
			result[i] = view.getUint32(i * 4, true);
		}
		return result;
	} finally {
		if (qPtr !== 0) exports.blood_free(qPtr, qLen);
		if (cPtr !== 0) exports.blood_free(cPtr, cLen);
		exports.blood_free(outPtr, outLen);
	}
}

/**
 * Batch natural alphanumeric sort powered by Blood WASM (`natural_sort_indices`).
 * Returns a permutation of 0-based indices into `labels`, or `null` if unavailable
 * or when `asciiOnly` is true (default) and any label contains non-ASCII characters
 * so locale-aware `Intl.Collator` can handle diacritics.
 */
export function naturalSortIndicesWithExports(
	exports: BloodWasmExports,
	labels: string[],
	options: { asciiOnly?: boolean } = {}
): number[] | null {
	if (typeof exports.natural_sort_indices !== 'function') return null;
	if (labels.length <= 1) return labels.length === 1 ? [0] : [];
	const asciiOnly = options.asciiOnly !== false;
	for (let i = 0; i < labels.length; i++) {
		if (labels[i].includes(UNIT_SEP)) return null;
		if (asciiOnly && NON_ASCII_RE.test(labels[i])) return null;
	}

	const candBytes = encoder.encode(labels.join(UNIT_SEP));
	const cLen = candBytes.byteLength;
	const outLen = labels.length * 4;

	const cPtr = cLen > 0 ? exports.blood_alloc(cLen, 16) >>> 0 : 0;
	if (cLen > 0 && cPtr === 0) return null;
	const outPtr = exports.blood_alloc(outLen, 16) >>> 0;
	if (outPtr === 0) {
		if (cPtr !== 0) exports.blood_free(cPtr, cLen);
		return null;
	}

	try {
		if (cLen > 0) new Uint8Array(exports.memory.buffer, cPtr, cLen).set(candBytes);

		const count = exports.natural_sort_indices(cPtr, cLen, outPtr, outLen) >>> 0;
		if (count === SPEED_OVERFLOW || count !== labels.length) return null;

		const view = new DataView(exports.memory.buffer, outPtr, count * 4);
		const result = new Array<number>(count);
		for (let i = 0; i < count; i++) {
			result[i] = view.getUint32(i * 4, true);
		}
		return result;
	} finally {
		if (cPtr !== 0) exports.blood_free(cPtr, cLen);
		exports.blood_free(outPtr, outLen);
	}
}
