import { browser } from '$app/environment';

export type ReadingChannel = 'standard' | 'speed';
export type ReaderMode = 'epub_paginated' | 'continuous_text' | 'pdf' | 'comic' | 'audio' | 'speed';
export type ProgressSyncState = 'restoring' | 'saving' | 'synced' | 'offline' | 'conflict' | 'error';

export interface ReaderFile {
	availability?: import('$lib/utils/file-availability').FileAvailability;
	id: number;
	format: string;
	hash?: string;
	path?: string;
}

export interface StoredReadingLocator {
	revision: number;
	locator: Record<string, unknown>;
}

export interface ReadingPosition {
	id?: number;
	book_id: number;
	file_id: number;
	channel: ReadingChannel;
	percent: number;
	active_reader_mode: ReaderMode;
	locators: Record<string, StoredReadingLocator>;
	source_hash: string;
	revision: number;
	updated_at_ms: number;
}

export interface ReadingCheckpoint {
	readerMode: ReaderMode;
	percent: number;
	locator?: Record<string, unknown>;
	reachedEnd?: boolean;
}

interface ReadingProgressOptions {
	bookId: number;
	file: ReaderFile;
	channel: ReadingChannel;
	readerMode: ReaderMode;
	onStateChange?: (state: ProgressSyncState) => void;
	isActivityActive?: () => boolean;
	idleTimeoutMs?: number | null;
	allowBackgroundPlayback?: boolean;
}

interface OutboxRecord {
	key: string;
	checkpoint: ReadingCheckpoint;
	updatedAt: number;
}

interface CheckpointAttempt {
	checkpoint: ReadingCheckpoint;
	clientSequence: number;
	baseRevision: number;
}

interface ConflictDetail {
	message: string;
	reloadRemote: () => void;
	takeOver: () => Promise<void>;
}

const DB_NAME = 'cryptorum-reading-progress';
const STORE_NAME = 'checkpoints';
const DB_VERSION = 1;
const ACTIVITY_HEARTBEAT_MS = 15_000;
const MAX_ACTIVITY_SAMPLE_MS = ACTIVITY_HEARTBEAT_MS * 2;
const DEFAULT_READING_IDLE_TIMEOUT_MS = 5 * 60_000;
let outboxDatabasePromise: Promise<IDBDatabase | null> | null = null;

function openOutbox(): Promise<IDBDatabase | null> {
	if (typeof indexedDB === 'undefined') return Promise.resolve(null);
	if (outboxDatabasePromise) return outboxDatabasePromise;
	outboxDatabasePromise = new Promise((resolve) => {
		const request = indexedDB.open(DB_NAME, DB_VERSION);
		request.onupgradeneeded = () => {
			if (!request.result.objectStoreNames.contains(STORE_NAME)) {
				request.result.createObjectStore(STORE_NAME, { keyPath: 'key' });
			}
		};
		request.onsuccess = () => resolve(request.result);
		request.onerror = () => {
			outboxDatabasePromise = null;
			resolve(null);
		};
	});
	return outboxDatabasePromise;
}

async function readOutbox(key: string): Promise<OutboxRecord | null> {
	const db = await openOutbox();
	if (!db) return null;
	return new Promise((resolve) => {
		const request = db.transaction(STORE_NAME, 'readonly').objectStore(STORE_NAME).get(key);
		request.onsuccess = () => resolve((request.result as OutboxRecord | undefined) ?? null);
		request.onerror = () => resolve(null);
	});
}

async function writeOutbox(record: OutboxRecord): Promise<void> {
	const db = await openOutbox();
	if (!db) return;
	await new Promise<void>((resolve) => {
		const request = db.transaction(STORE_NAME, 'readwrite').objectStore(STORE_NAME).put(record);
		request.onsuccess = () => resolve();
		request.onerror = () => resolve();
	});
}

async function deleteOutbox(key: string): Promise<void> {
	const db = await openOutbox();
	if (!db) return;
	await new Promise<void>((resolve) => {
		const request = db.transaction(STORE_NAME, 'readwrite').objectStore(STORE_NAME).delete(key);
		request.onsuccess = () => resolve();
		request.onerror = () => resolve();
	});
}

function clampPercent(percent: number): number {
	if (!Number.isFinite(percent)) return 0;
	return Number(Math.max(0, Math.min(100, percent)).toFixed(4));
}

export function shouldApplyLocalCheckpoint(
	remote: Pick<ReadingPosition, 'percent' | 'updated_at_ms'>,
	local: { checkpoint: ReadingCheckpoint; updatedAt: number } | null
): boolean {
	if (!local?.checkpoint) return false;
	if ((local.updatedAt ?? 0) < (remote.updated_at_ms ?? 0)) return false;
	const localPercent = clampPercent(local.checkpoint.percent);
	// A near-zero local checkpoint is the usual leftover from a failed resume.
	// Never let it clobber substantial remote progress, even if its timestamp is newer.
	if (remote.percent >= 1 && localPercent < 1 && remote.percent - localPercent >= 1) {
		return false;
	}
	return true;
}

function dispatchConflict(detail: ConflictDetail) {
	if (!browser) return;
	window.dispatchEvent(new CustomEvent<ConflictDetail>('cryptorum-progress-conflict', { detail }));
}

function dispatchConflictClear() {
	if (!browser) return;
	window.dispatchEvent(new CustomEvent('cryptorum-progress-conflict-clear'));
}

export class ReadingProgressController {
	readonly bookId: number;
	readonly file: ReaderFile;
	readonly channel: ReadingChannel;
	readerMode: ReaderMode;
	position: ReadingPosition;
	state: ProgressSyncState = 'restoring';

	private sessionId: number | null = null;
	private clientSequence = 0;
	private pending: ReadingCheckpoint | null = null;
	private activeAttempt: CheckpointAttempt | null = null;
	private inFlight: Promise<void> | null = null;
	private paused = false;
	private ended = false;
	private permanentlyEnded = false;
	private visibilityPaused = false;
	private destroyed = false;
	private checkpointTimer: ReturnType<typeof setInterval> | null = null;
	private activityTimer: ReturnType<typeof setInterval> | null = null;
	private retryTimer: ReturnType<typeof setTimeout> | null = null;
	private retryAttempt = 0;
	private activityMilliseconds = 0;
	private lastActivitySampleAt = 0;
	private lastActivitySentSeconds = 0;
	private lastInteractionAt = Date.now();
	private windowFocused = true;
	private activityInFlight: Promise<void> | null = null;
	private lifecycleTransition: Promise<void> = Promise.resolve();
	private onStateChange?: (state: ProgressSyncState) => void;
	private isActivityActive: () => boolean;
	private idleTimeoutMs: number | null;
	private allowBackgroundPlayback: boolean;
	private onlineHandler = () => {
		if (this.paused || this.visibilityPaused || this.permanentlyEnded) return;
		if (this.sessionId === null) {
			void this.start();
		} else {
			void this.flush();
		}
	};
	private focusHandler = () => {
		this.accrueActivity();
		this.windowFocused = true;
		this.lastInteractionAt = Date.now();
		void this.verifyAuthority();
	};
	private blurHandler = () => {
		this.accrueActivity();
		this.windowFocused = false;
	};
	private interactionHandler = () => this.markActivity();
	private visibilityHandler = () => {
		if (document.visibilityState === 'hidden') {
			this.accrueActivity();
			if (!this.allowBackgroundPlayback) {
				this.visibilityPaused = true;
			}
			void this.flush(true);
			void this.sendActivityHeartbeat(true);
			return;
		}
		this.visibilityPaused = false;
		this.windowFocused = true;
		this.lastActivitySampleAt = Date.now();
		this.lastInteractionAt = Date.now();
		this.lifecycleTransition = this.lifecycleTransition
			.then(async () => {
				if (this.destroyed || this.permanentlyEnded || this.paused) return;
				if (this.sessionId === null) {
					await this.start();
				} else {
					await this.verifyAuthority();
				}
			})
			.catch(() => undefined);
	};

	constructor(options: ReadingProgressOptions) {
		this.bookId = options.bookId;
		this.file = options.file;
		this.channel = options.channel;
		this.readerMode = options.readerMode;
		this.onStateChange = options.onStateChange;
		this.isActivityActive = options.isActivityActive ?? (() => true);
		this.idleTimeoutMs = options.idleTimeoutMs === undefined
			? DEFAULT_READING_IDLE_TIMEOUT_MS
			: options.idleTimeoutMs;
		this.allowBackgroundPlayback = options.allowBackgroundPlayback === true;
		this.position = {
			book_id: options.bookId,
			file_id: options.file.id,
			channel: options.channel,
			percent: 0,
			active_reader_mode: options.readerMode,
			locators: {},
			source_hash: options.file.hash ?? '',
			revision: 0,
			updated_at_ms: 0
		};
		if (browser) {
			window.addEventListener('online', this.onlineHandler);
			window.addEventListener('focus', this.focusHandler);
			window.addEventListener('pageshow', this.focusHandler);
			window.addEventListener('blur', this.blurHandler);
			window.addEventListener('pointerdown', this.interactionHandler, { passive: true });
			window.addEventListener('keydown', this.interactionHandler);
			window.addEventListener('wheel', this.interactionHandler, { passive: true });
			window.addEventListener('touchstart', this.interactionHandler, { passive: true });
			document.addEventListener('visibilitychange', this.visibilityHandler);
			this.activityTimer = setInterval(() => {
				this.accrueActivity();
				void this.sendActivityHeartbeat();
			}, ACTIVITY_HEARTBEAT_MS);
		}
	}

	private get outboxKey() {
		return `${this.bookId}:${this.file.id}:${this.channel}`;
	}

	private get remoteReloadKey() {
		return `cryptorum-progress-remote:${this.outboxKey}`;
	}

	private setState(state: ProgressSyncState) {
		this.state = state;
		this.onStateChange?.(state);
	}

	private markActivity() {
		this.accrueActivity();
		this.lastInteractionAt = Date.now();
	}

	private accrueActivity() {
		const now = Date.now();
		if (this.lastActivitySampleAt === 0) {
			this.lastActivitySampleAt = now;
			return;
		}
		const elapsed = Math.max(0, Math.min(MAX_ACTIVITY_SAMPLE_MS, now - this.lastActivitySampleAt));
		this.lastActivitySampleAt = now;
		const hidden = typeof document !== 'undefined' && document.visibilityState === 'hidden';
		if (
			this.sessionId === null ||
			this.ended ||
			this.visibilityPaused ||
			this.permanentlyEnded ||
			(!this.allowBackgroundPlayback && (!this.windowFocused || hidden)) ||
			!this.isActivityActive()
		) return;
		if (this.idleTimeoutMs !== null && now - this.lastInteractionAt > this.idleTimeoutMs) return;
		this.activityMilliseconds += elapsed;
	}

	private resetSessionActivity() {
		this.activityMilliseconds = 0;
		this.lastActivitySentSeconds = 0;
		this.lastActivitySampleAt = Date.now();
		this.lastInteractionAt = Date.now();
	}

	private async sendActivityHeartbeat(keepalive = false): Promise<void> {
		if ((!keepalive && this.activityInFlight) || this.sessionId === null || this.ended) return;
		const sessionId = this.sessionId;
		const activeSeconds = Math.floor(this.activityMilliseconds / 1000);
		if (activeSeconds <= this.lastActivitySentSeconds) return;
		const request = (async () => {
			try {
				const response = await fetch(`/api/books/${this.bookId}/reading-sessions/${sessionId}/activity`, {
					method: 'PUT',
					credentials: 'same-origin',
					headers: { 'Content-Type': 'application/json' },
					body: JSON.stringify({ active_seconds: activeSeconds }),
					keepalive
				});
				if (response.ok && this.sessionId === sessionId) {
					this.lastActivitySentSeconds = Math.max(this.lastActivitySentSeconds, activeSeconds);
				}
			} catch {
				// The next cumulative heartbeat safely retries all active time.
			}
		})();
		if (keepalive) return request;
		this.activityInFlight = request.finally(() => {
			this.activityInFlight = null;
		});
		return this.activityInFlight;
	}

	async start(): Promise<ReadingPosition> {
		if (this.permanentlyEnded || this.destroyed) return this.position;
		this.setState('restoring');
		if (browser) {
			const rawRemote = sessionStorage.getItem(this.remoteReloadKey);
			if (rawRemote) {
				sessionStorage.removeItem(this.remoteReloadKey);
				try {
					this.position = JSON.parse(rawRemote) as ReadingPosition;
					this.position.locators ||= {};
					this.paused = true;
					this.setState('conflict');
					setTimeout(() => this.pauseForConflict('remote_loaded', this.position), 0);
					return this.position;
				} catch {
					// Ignore malformed transient state and start normally.
				}
			}
		}
		const local = await readOutbox(this.outboxKey);
		try {
			const response = await fetch(`/api/books/${this.bookId}/reading-sessions`, {
				method: 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					file_id: this.file.id,
					channel: this.channel,
					reader_mode: this.readerMode
				})
			});
			if (!response.ok) throw new Error(`Session start failed (${response.status})`);
			const data = await response.json();
			this.sessionId = data.session.id;
			this.clientSequence = 0;
			this.ended = false;
			this.paused = false;
			this.resetSessionActivity();
			this.position = data.position as ReadingPosition;
			this.position.locators ||= {};
			if (local && shouldApplyLocalCheckpoint(this.position, local)) {
				this.pending = local.checkpoint;
				await this.flush();
			} else if (local) {
				await deleteOutbox(this.outboxKey);
			}
			this.setState(this.pending ? 'saving' : 'synced');
			return this.position;
		} catch (error) {
			if (local && shouldApplyLocalCheckpoint(this.position, local)) {
				this.pending = local.checkpoint;
				this.position = positionFromCheckpoint(this.position, local.checkpoint);
			}
			this.setState(typeof navigator !== 'undefined' && !navigator.onLine ? 'offline' : 'error');
			console.error('Failed to start reading progress session:', error);
			return this.position;
		}
	}

	async checkpoint(checkpoint: ReadingCheckpoint): Promise<void> {
		const normalized: ReadingCheckpoint = {
			...checkpoint,
			percent: clampPercent(checkpoint.percent)
		};
		this.readerMode = normalized.readerMode;
		this.pending = normalized;
		this.position = positionFromCheckpoint(this.position, normalized);
		await writeOutbox({ key: this.outboxKey, checkpoint: normalized, updatedAt: Date.now() });
		if (!this.paused) await this.flush();
	}

	async flush(keepalive = false): Promise<void> {
		if ((!this.pending && !this.activeAttempt) || this.paused || this.sessionId === null) return;
		if (this.inFlight) {
			if (keepalive) {
				this.dispatchKeepalivePosition(this.sessionId);
			}
			return this.inFlight;
		}
		this.inFlight = this.flushLoop(keepalive).finally(() => {
			this.inFlight = null;
		});
		return this.inFlight;
	}

	private async flushLoop(keepalive = false): Promise<void> {
		while ((this.pending || this.activeAttempt) && !this.paused && this.sessionId !== null) {
			if (!this.activeAttempt) {
				const checkpoint = this.pending;
				if (!checkpoint) return;
				this.pending = null;
				this.activeAttempt = {
					checkpoint,
					clientSequence: ++this.clientSequence,
					baseRevision: this.position.revision
				};
			}
			const attempt = this.activeAttempt;
			this.setState('saving');
			try {
				const response = await fetch(
					`/api/books/${this.bookId}/reading-sessions/${this.sessionId}/position`,
					{
						method: 'PUT',
						credentials: 'same-origin',
						headers: { 'Content-Type': 'application/json' },
						body: JSON.stringify({
							client_sequence: attempt.clientSequence,
							base_revision: attempt.baseRevision,
							reader_mode: attempt.checkpoint.readerMode,
							percent: attempt.checkpoint.percent,
							locator: attempt.checkpoint.locator,
							source_hash: this.file.hash ?? '',
							reached_end: attempt.checkpoint.reachedEnd === true
						}),
						keepalive
					}
				);
				if (response.status === 409) {
					const data = await response.json();
					this.pending ??= attempt.checkpoint;
					this.activeAttempt = null;
					this.pauseForConflict(data.reason ?? 'session_superseded', data.position);
					return;
				}
				if (!response.ok) throw new Error(`Checkpoint failed (${response.status})`);
				const data = await response.json();
				this.position = data.position as ReadingPosition;
				this.activeAttempt = null;
				this.retryAttempt = 0;
				if (this.retryTimer) {
					clearTimeout(this.retryTimer);
					this.retryTimer = null;
				}
				if (!this.pending) {
					await deleteOutbox(this.outboxKey);
					this.setState('synced');
				}
			} catch (error) {
				this.setState(typeof navigator !== 'undefined' && !navigator.onLine ? 'offline' : 'error');
				console.error('Failed to save reading progress:', error);
				const retryDelay = Math.min(30_000, 1000 * 2 ** Math.min(this.retryAttempt, 5));
				this.retryAttempt += 1;
				if (this.retryTimer) clearTimeout(this.retryTimer);
				this.retryTimer = setTimeout(() => {
					this.retryTimer = null;
					void this.flush();
				}, retryDelay);
				return;
			}
		}
	}

	private pauseForConflict(reason: string, remotePosition?: ReadingPosition) {
		this.paused = true;
		this.setState('conflict');
		dispatchConflict({
			message: reason === 'source_changed'
				? 'This book file changed while the reader was open. Progress saving is paused.'
				: reason === 'remote_loaded'
					? 'The remote position is loaded. Progress saving remains paused until you take over.'
					: 'This book was opened in a newer reader session. Progress saving is paused.',
			reloadRemote: () => {
				this.pending = null;
				this.activeAttempt = null;
				if (remotePosition) {
					this.position = reason === 'source_changed'
						? { ...remotePosition, locators: {}, source_hash: this.file.hash ?? '' }
						: remotePosition;
					sessionStorage.setItem(this.remoteReloadKey, JSON.stringify(this.position));
				}
				void deleteOutbox(this.outboxKey).finally(() => window.location.reload());
			},
			takeOver: async () => {
				if (!this.pending) {
					const stored = this.position.locators?.[this.readerMode];
					this.pending = {
						readerMode: this.readerMode,
						percent: this.position.percent,
						locator: stored?.locator
					};
					await writeOutbox({ key: this.outboxKey, checkpoint: this.pending, updatedAt: Date.now() });
				}
				this.paused = false;
				await this.start();
			}
		});
	}

	async verifyAuthority(): Promise<void> {
		if (
			this.sessionId === null ||
			this.paused ||
			this.ended ||
			this.pending ||
			this.activeAttempt ||
			this.inFlight
		) return;
		const sessionId = this.sessionId;
		try {
			const response = await fetch(`/api/books/${this.bookId}/reading-sessions/${sessionId}/position`, {
				credentials: 'same-origin',
				cache: 'no-store'
			});
			if (this.destroyed || this.ended || this.paused || this.sessionId !== sessionId) return;
			if (response.status === 409) {
				const data = await response.json();
				this.pauseForConflict(data.reason ?? 'session_superseded', data.position);
				return;
			}
			if (!response.ok) return;
			const data = await response.json();
			const remote = data.position as ReadingPosition;
			if (
				remote.revision > this.position.revision &&
				!this.pending &&
				!this.activeAttempt &&
				!this.inFlight
			) {
				this.pauseForConflict('remote_updated', remote);
			}
		} catch {
			// Focus verification is advisory; the durable save path handles retries.
		}
	}

	startPeriodicCheckpoint(capture: () => ReadingCheckpoint | null, intervalMs = 10_000) {
		this.stopPeriodicCheckpoint();
		this.checkpointTimer = setInterval(() => {
			const checkpoint = capture();
			if (checkpoint) void this.checkpoint(checkpoint);
		}, intervalMs);
	}

	stopPeriodicCheckpoint() {
		if (this.checkpointTimer) {
			clearInterval(this.checkpointTimer);
			this.checkpointTimer = null;
		}
	}

	private dispatchKeepalivePosition(sessionId: number) {
		if (this.paused) return;
		let attempt: CheckpointAttempt | null = null;
		if (this.pending) {
			const checkpoint = this.pending;
			this.pending = null;
			attempt = {
				checkpoint,
				clientSequence: ++this.clientSequence,
				baseRevision: this.position.revision
			};
		} else if (this.activeAttempt) {
			attempt = this.activeAttempt;
		}
		if (!attempt) return;
		void fetch(`/api/books/${this.bookId}/reading-sessions/${sessionId}/position`, {
			method: 'PUT',
			credentials: 'same-origin',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({
				client_sequence: attempt.clientSequence,
				base_revision: attempt.baseRevision,
				reader_mode: attempt.checkpoint.readerMode,
				percent: attempt.checkpoint.percent,
				locator: attempt.checkpoint.locator,
				source_hash: this.file.hash ?? '',
				reached_end: attempt.checkpoint.reachedEnd === true
			}),
			keepalive: true
		}).catch(() => undefined);
	}

	private async closeCurrentSession(keepalive = false): Promise<void> {
		if (this.ended || this.sessionId === null) return;
		this.accrueActivity();
		const sessionId = this.sessionId;
		const activeSeconds = Math.floor(this.activityMilliseconds / 1000);
		this.ended = true;
		if (keepalive) {
			this.dispatchKeepalivePosition(sessionId);
		} else {
			await this.flush();
		}
		this.sessionId = null;
		try {
			await fetch(`/api/books/${this.bookId}/reading-sessions/${sessionId}`, {
				method: 'PUT',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ active_seconds: activeSeconds }),
				keepalive
			});
		} catch {
			// Periodic cumulative heartbeats limit lost time if an exit request fails.
		}
	}

	async end(keepalive = false): Promise<void> {
		if (this.permanentlyEnded) return;
		this.accrueActivity();
		this.permanentlyEnded = true;
		this.visibilityPaused = true;
		this.stopPeriodicCheckpoint();
		if (!keepalive) {
			await this.lifecycleTransition.catch(() => undefined);
		}
		await this.closeCurrentSession(keepalive);
	}

	destroy() {
		const hadConflict = this.paused;
		this.destroyed = true;
		this.stopPeriodicCheckpoint();
		if (this.activityTimer) {
			clearInterval(this.activityTimer);
			this.activityTimer = null;
		}
		if (this.retryTimer) {
			clearTimeout(this.retryTimer);
			this.retryTimer = null;
		}
		if (hadConflict) {
			dispatchConflictClear();
		}
		if (browser) {
			window.removeEventListener('online', this.onlineHandler);
			window.removeEventListener('focus', this.focusHandler);
			window.removeEventListener('pageshow', this.focusHandler);
			window.removeEventListener('blur', this.blurHandler);
			window.removeEventListener('pointerdown', this.interactionHandler);
			window.removeEventListener('keydown', this.interactionHandler);
			window.removeEventListener('wheel', this.interactionHandler);
			window.removeEventListener('touchstart', this.interactionHandler);
			document.removeEventListener('visibilitychange', this.visibilityHandler);
		}
	}
}

function positionFromCheckpoint(position: ReadingPosition, checkpoint: ReadingCheckpoint): ReadingPosition {
	const locators = { ...(position.locators ?? {}) };
	if (checkpoint.locator) {
		locators[checkpoint.readerMode] = {
			revision: position.revision,
			locator: checkpoint.locator
		};
	}
	return {
		...position,
		percent: clampPercent(checkpoint.percent),
		active_reader_mode: checkpoint.readerMode,
		locators
	};
}

export function readingPositionAsLegacy(position: ReadingPosition | null | undefined, mode: ReaderMode) {
	if (!position) return null;
	const stored = position.locators?.[mode];
	const locator = stored?.revision === position.revision ? stored.locator : undefined;
	return {
		percent: position.percent ?? 0,
		cfi: locator?.type === 'epub_cfi' ? locator.cfi : undefined,
		page: locator?.type === 'pdf_page' || locator?.type === 'comic_page' ? locator.page : undefined,
		seconds: locator?.type === 'audio_time' ? locator.seconds : undefined,
		duration: locator?.type === 'audio_time' ? locator.duration : undefined,
		text_anchor: locator?.type === 'text_quote' ? locator : undefined,
		speed_reader_word_index: locator?.type === 'word_index' ? locator.word_index : undefined,
		speed_reader_word_count: locator?.type === 'word_index' ? locator.word_count : undefined,
		speed_reader_text_fingerprint: locator?.type === 'word_index' ? locator.text_fingerprint : undefined,
		speed_reader_anchor_words: locator?.type === 'word_index' ? locator.anchor_words : undefined,
		speed_reader_percent: position.channel === 'speed' ? position.percent : 0
	};
}

export function selectReaderFile(
	files: ReaderFile[],
	requestedFormat: string,
	fallbackFormats: string[] = [],
	explicitFileId?: string | number | null
): ReaderFile | null {
	const rawFileId = explicitFileId !== undefined && explicitFileId !== null && String(explicitFileId).trim() !== ''
		? explicitFileId
		: browser
			? new URLSearchParams(window.location.search).get('file_id')
			: null;
	const requestedFileId = Number(rawFileId);
	if (requestedFileId > 0) {
		const exactFile = files.find((file) => file.id === requestedFileId);
		if (exactFile) return exactFile;
	}
	const normalized = requestedFormat.trim().toLowerCase();
	if (normalized) {
		const exact = files.find((file) => file.format.toLowerCase() === normalized);
		if (exact) return exact;
	}
	for (const format of fallbackFormats) {
		const match = files.find((file) => file.format.toLowerCase() === format.toLowerCase());
		if (match) return match;
	}
	return files[0] ?? null;
}

export function withReaderFile(url: string, file: ReaderFile | null): string {
	if (!file) return url;
	const separator = url.includes('?') ? '&' : '?';
	return `${url}${separator}file_id=${encodeURIComponent(file.id)}`;
}
