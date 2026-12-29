import { describe, expect, it } from 'vitest';
import {
	fuzzyFilterIndicesWithExports,
	naturalSortIndicesWithExports,
	type BloodWasmExports
} from './blood-wasm';

function createMockExports(overrides: Partial<BloodWasmExports> = {}): {
	exports: BloodWasmExports;
	activeAllocs: Map<number, number>;
} {
	const memory = new WebAssembly.Memory({ initial: 1 });
	const activeAllocs = new Map<number, number>();
	let cursor = 64;

	const exports: BloodWasmExports = {
		memory,
		blood_alloc(size: number, align: number) {
			const mask = Math.max(1, align) - 1;
			cursor = (cursor + mask) & ~mask;
			const ptr = cursor;
			cursor += size;
			activeAllocs.set(ptr, size);
			return ptr;
		},
		blood_free(ptr: number) {
			activeAllocs.delete(ptr);
		},
		wasm_version: () => 1,
		speed_tokenize: () => 0,
		cover_smart_crop: () => 0n,
		natural_sort_cmp: () => 0,
		...overrides
	};

	return { exports, activeAllocs };
}

describe('blood-wasm batch helpers', () => {
	it('marshals fuzzy_filter_batch and frees all allocations', () => {
		const decoder = new TextDecoder();
		let seenQuery = '';
		let seenCands = '';

		const { exports, activeAllocs } = createMockExports({
			fuzzy_filter_batch(qPtr, qLen, cPtr, cLen, outPtr) {
				seenQuery = decoder.decode(new Uint8Array(exports.memory.buffer, qPtr, qLen));
				seenCands = decoder.decode(new Uint8Array(exports.memory.buffer, cPtr, cLen));
				const view = new DataView(exports.memory.buffer, outPtr, 8);
				view.setUint32(0, 0, true);
				view.setUint32(4, 2, true);
				return 2;
			}
		});

		const result = fuzzyFilterIndicesWithExports(exports, 'sandrsn', [
			'Brandon Sanderson',
			'Frank Herbert',
			'Sanderson, Brandon'
		]);

		expect(seenQuery).toBe('sandrsn');
		expect(seenCands).toBe('Brandon Sanderson\u001fFrank Herbert\u001fSanderson, Brandon');
		expect(result).toEqual([0, 2]);
		expect(activeAllocs.size).toBe(0);
	});

	it('falls back gracefully when unit separator appears in labels or export is missing', () => {
		const { exports } = createMockExports();
		expect(fuzzyFilterIndicesWithExports(exports, 'test', ['Alpha'])).toBeNull();
		expect(naturalSortIndicesWithExports(exports, ['Alpha', 'Beta'])).toBeNull();

		const { exports: withFn } = createMockExports({
			fuzzy_filter_batch: () => 0,
			natural_sort_indices: () => 0
		});
		expect(fuzzyFilterIndicesWithExports(withFn, 'test', ['Bad\u001fLabel'])).toBeNull();
		expect(naturalSortIndicesWithExports(withFn, ['Émile Zola', 'Arthur Clarke'])).toBeNull();
	});

	it('marshals natural_sort_indices and frees allocations', () => {
		const { exports, activeAllocs } = createMockExports({
			natural_sort_indices(_cPtr, _cLen, outPtr) {
				const view = new DataView(exports.memory.buffer, outPtr, 12);
				view.setUint32(0, 2, true);
				view.setUint32(4, 0, true);
				view.setUint32(8, 1, true);
				return 3;
			}
		});

		const order = naturalSortIndicesWithExports(exports, ['Book 2', 'Book 10', 'Book 1']);
		expect(order).toEqual([2, 0, 1]);
		expect(activeAllocs.size).toBe(0);
	});
});
