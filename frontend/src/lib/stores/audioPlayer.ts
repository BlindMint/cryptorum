import { checkReaderDelivery } from '$lib/utils/file-availability';
import { browser } from '$app/environment';
import { get, writable } from 'svelte/store';
import { readerSettings } from '$lib/stores/readerSettings';
import { ReadingProgressController, readingPositionAsLegacy } from '$lib/services/reading-progress';

export interface AudioQueueItem {
	id: number;
	audio_id?: number | null;
	book_id: number;
	file_id: number;
	title: string;
	authors: string[];
	filename: string;
	format: string;
	category?: 'audiobook' | 'music' | 'podcast';
	album?: string;
	show_title?: string;
	duration_seconds?: number;
	playback_speed?: number | null;
	position_seconds?: number;
	listening_status?: 'unplayed' | 'in_progress' | 'played';
	stream_url?: string;
	chapter_count?: number;
	unavailable?: boolean;
}

export interface AudioChapter { id: number; position: number; title: string; start_seconds: number; end_seconds: number; }
export interface AudioBookmark { id: number; audio_id: number; seconds: number; label: string; created_at: number; }
export type AudioPlayerPanel = 'queue' | 'chapters' | 'bookmarks';
export type AudioSleepMode = 'off' | 'timer' | 'track' | 'chapter';
export type AudioRepeatMode = 'off' | 'all' | 'one';

export interface AudioDuplicatePrompt {
	title: string;
}

interface QueueResponse {
	items: AudioQueueItem[];
	current_item_id: number | null;
}

export interface AudioPlayerState {
	items: AudioQueueItem[];
	currentItemId: number | null;
	isPlaying: boolean;
	isLoading: boolean;
	currentTime: number;
	duration: number;
	playbackSpeed: number;
	volume: number;
	muted: boolean;
	shuffleEnabled: boolean;
	repeatMode: AudioRepeatMode;
	duplicatePrompt: AudioDuplicatePrompt | null;
	sleepTimerRemaining: number | null;
	sleepTimerMinutes: number | null;
	sleepMode: AudioSleepMode;
	chapters: AudioChapter[];
	bookmarks: AudioBookmark[];
	activePanel: AudioPlayerPanel;
	contextLoading: boolean;
	expanded: boolean;
	queueOpen: boolean;
	dismissed: boolean;
	initialized: boolean;
	error: string;
}

const initialState: AudioPlayerState = {
	items: [],
	currentItemId: null,
	isPlaying: false,
	isLoading: false,
	currentTime: 0,
	duration: 0,
	playbackSpeed: 1,
	volume: 1,
	muted: false,
	shuffleEnabled: false,
	repeatMode: 'off',
	duplicatePrompt: null,
	sleepTimerRemaining: null,
	sleepTimerMinutes: null,
	sleepMode: 'off',
	chapters: [],
	bookmarks: [],
	activePanel: 'queue',
	contextLoading: false,
	expanded: false,
	queueOpen: false,
	dismissed: false,
	initialized: false,
	error: ''
};

function createAudioPlayerStore() {
	const { subscribe, update, set } = writable<AudioPlayerState>(initialState);
	let audio: HTMLAudioElement | null = null;
	let progress: ReadingProgressController | null = null;
	let unsubscribeSettings: (() => void) | null = null;
	let pendingSeek: number | null = null;
	let pendingSeekPercent: number | null = null;
	let initializedPromise: Promise<void> | null = null;
	let sleepTimerInterval: ReturnType<typeof setInterval> | null = null;
	let listeningInterval: ReturnType<typeof setInterval> | null = null;
	let listeningItem: AudioQueueItem | null = null;
	let sleepChapterEnd: number | null = null;
	let prepareToken = 0;
	let lastMediaPositionSecond = -1;
	let volumeBeforeMute = 1;
	let audioConfigured = false;
	let shuffleRemaining: number[] = [];
	let shuffleHistory: number[] = [];
	let duplicatePromptResolver: ((confirmed: boolean) => void) | null = null;

	function ensureAudioElement(): HTMLAudioElement | null {
		if (!browser) return null;
		if (audio) return audio;

		const element = document.createElement('audio');
		element.preload = 'metadata';
		element.setAttribute('playsinline', '');
		element.dataset.cryptorumAudioHost = 'true';
		element.setAttribute('aria-hidden', 'true');
		Object.assign(element.style, {
			position: 'fixed',
			width: '1px',
			height: '1px',
			opacity: '0',
			pointerEvents: 'none',
			inset: '0 auto auto 0'
		});
		element.addEventListener('loadedmetadata', handleLoadedMetadata);
		element.addEventListener('timeupdate', handleTimeUpdate);
		element.addEventListener('playing', handlePlaying);
		element.addEventListener('pause', handlePause);
		element.addEventListener('waiting', handleWaiting);
		element.addEventListener('error', handleError);
		element.addEventListener('ended', () => void handleEnded());
		document.body.appendChild(element);
		audio = element;
		return element;
	}

	function currentItem(state = get({ subscribe })): AudioQueueItem | null {
		return state.items.find((item) => item.id === state.currentItemId) ?? null;
	}

	function setMediaSessionAction(action: MediaSessionAction, handler: MediaSessionActionHandler | null) {
		if (!browser || !('mediaSession' in navigator) || typeof MediaMetadata === 'undefined') return;
		try {
			navigator.mediaSession.setActionHandler(action, handler);
		} catch {
			// Some browsers expose Media Session but omit individual actions.
		}
	}

	function updateMediaSessionMetadata(item: AudioQueueItem | null) {
		if (!browser || !('mediaSession' in navigator) || typeof MediaMetadata === 'undefined') return;
		if (!item) {
			navigator.mediaSession.metadata = null;
			return;
		}
		navigator.mediaSession.metadata = new MediaMetadata({
			title: item.title,
			artist: item.authors.join(', '),
			album: item.filename,
			artwork: [{ src: new URL(`/api/covers/${item.book_id}/thumb?size=medium`, window.location.origin).href }]
		});
	}

	function syncMediaSessionPosition(force = false) {
		if (!audio || !browser || !('mediaSession' in navigator) || !Number.isFinite(audio.duration) || audio.duration <= 0) return;
		const second = Math.floor(audio.currentTime);
		if (!force && second === lastMediaPositionSecond) return;
		lastMediaPositionSecond = second;
		try {
			navigator.mediaSession.setPositionState({
				duration: audio.duration,
				position: Math.max(0, Math.min(audio.duration, audio.currentTime)),
				playbackRate: audio.playbackRate
			});
		} catch {
			// Ignore transient metadata and duration races.
		}
	}

	function clearSleepTimer() {
		if (sleepTimerInterval) clearInterval(sleepTimerInterval);
		sleepTimerInterval = null;
		sleepChapterEnd = null;
		update((state) => ({ ...state, sleepTimerRemaining: null, sleepTimerMinutes: null, sleepMode: 'off' }));
	}

	function setSleepTimer(minutes: number | null) {
		if (sleepTimerInterval) clearInterval(sleepTimerInterval);
		sleepTimerInterval = null;
		if (!minutes || minutes <= 0) {
			update((state) => ({ ...state, sleepTimerRemaining: null, sleepTimerMinutes: null, sleepMode: 'off' }));
			return;
		}
		const endsAt = Date.now() + minutes * 60_000;
		update((state) => ({ ...state, sleepTimerMinutes: minutes, sleepMode: 'timer' }));
		const tick = () => {
			const remaining = Math.max(0, Math.ceil((endsAt - Date.now()) / 1000));
			if (remaining <= 0) {
				audio?.pause();
				clearSleepTimer();
				return;
			}
			update((state) => ({ ...state, sleepTimerRemaining: remaining }));
		};
		tick();
		sleepTimerInterval = setInterval(tick, 1000);
	}

	function resolveChapterSleepEnd(chapters: AudioChapter[], currentTime: number): number | null {
		const active = chapters.find((entry) => currentTime >= entry.start_seconds && currentTime < entry.end_seconds);
		if (active) return active.end_seconds;
		const nextChapter = chapters.find((entry) => entry.end_seconds > currentTime);
		return nextChapter ? nextChapter.end_seconds : null;
	}

	function setSleepMode(mode: AudioSleepMode, minutes?: number) {
		if (mode === 'timer') { setSleepTimer(minutes ?? 15); return; }
		if (sleepTimerInterval) clearInterval(sleepTimerInterval);
		sleepTimerInterval = null;
		sleepChapterEnd = mode === 'chapter'
			? resolveChapterSleepEnd(get({ subscribe }).chapters, audio?.currentTime ?? 0)
			: null;
		update((state) => ({ ...state, sleepMode: mode, sleepTimerRemaining: null, sleepTimerMinutes: null }));
	}

	function applyQueue(response: QueueResponse) {
		const previous = get({ subscribe });
		update((state) => ({
			...state,
			items: response.items ?? [],
			currentItemId: response.current_item_id ?? response.items?.[0]?.id ?? null,
			initialized: true
		}));
		const validIDs = new Set((response.items ?? []).filter((item) => !item.unavailable).map((item) => item.id));
		shuffleRemaining = shuffleRemaining.filter((id) => validIDs.has(id));
		shuffleHistory = shuffleHistory.filter((id) => validIDs.has(id));
		if (previous.shuffleEnabled) {
			const previousIDs = new Set(previous.items.map((item) => item.id));
			for (const item of response.items ?? []) {
				if (!item.unavailable && item.id !== response.current_item_id && !previousIDs.has(item.id)) shuffleRemaining.push(item.id);
			}
		}
	}

	function resetShuffleTraversal(state = get({ subscribe })) {
		shuffleRemaining = state.items.filter((item) => !item.unavailable && item.id !== state.currentItemId).map((item) => item.id);
		shuffleHistory = state.currentItemId === null ? [] : [state.currentItemId];
	}

	function setShuffleEnabled(enabled: boolean) {
		update((state) => ({ ...state, shuffleEnabled: enabled }));
		if (enabled) resetShuffleTraversal();
		else {
			shuffleRemaining = [];
			shuffleHistory = [];
		}
	}

	function toggleShuffle() {
		setShuffleEnabled(!get({ subscribe }).shuffleEnabled);
	}

	function cycleRepeatMode() {
		update((state) => ({ ...state, repeatMode: state.repeatMode === 'off' ? 'all' : state.repeatMode === 'all' ? 'one' : 'off' }));
	}

	function requestDuplicateConfirmation(title: string): Promise<boolean> {
		return new Promise((resolve) => {
			duplicatePromptResolver?.(false);
			duplicatePromptResolver = resolve;
			update((state) => ({ ...state, duplicatePrompt: { title } }));
		});
	}

	function resolveDuplicatePrompt(confirmed: boolean, dontAskAgain = false) {
		if (confirmed && dontAskAgain) readerSettings.updateAudio({ confirmQueueDuplicates: false });
		const resolve = duplicatePromptResolver;
		duplicatePromptResolver = null;
		update((state) => ({ ...state, duplicatePrompt: null }));
		resolve?.(confirmed);
	}

	async function requestQueue(path = '', options?: RequestInit): Promise<QueueResponse> {
		const response = await fetch(`/api/audio/queue${path}`, {
			credentials: 'same-origin',
			...options,
			headers: options?.body ? { 'Content-Type': 'application/json', ...options.headers } : options?.headers
		});
		if (!response.ok) {
			let message = `Audio queue request failed (${response.status})`;
			try {
				const body = await response.json();
				message = body.error || body.message || message;
			} catch {
				// Keep the status-based message.
			}
			throw new Error(message);
		}
		return response.json();
	}

	async function initialize() {
		if (!browser) return;
		configureAudioElement();
		if (initializedPromise) return initializedPromise;
		initializedPromise = (async () => {
			try {
				applyQueue(await requestQueue());
				const state = get({ subscribe });
				if (state.currentItemId) await prepareCurrent(false);
			} catch (error) {
				update((state) => ({ ...state, initialized: true, error: error instanceof Error ? error.message : 'Unable to load audio queue' }));
			}
		})();
		return initializedPromise;
	}

	async function loadCurrentContext(item = currentItem()) {
		if (!item?.audio_id) {
			update((state) => ({ ...state, chapters: [], bookmarks: [], contextLoading: false }));
			return;
		}
		update((state) => ({ ...state, contextLoading: true }));
		try {
			const response = await fetch(`/api/audio/items/${item.audio_id}`, { credentials: 'same-origin' });
			if (!response.ok) throw new Error('Unable to load audio details');
			const data = await response.json();
			if (currentItem()?.audio_id !== item.audio_id) return;
			update((state) => ({ ...state, chapters: data.chapters ?? [], bookmarks: data.bookmarks ?? [], contextLoading: false }));
		} catch {
			update((state) => ({ ...state, chapters: [], bookmarks: [], contextLoading: false }));
		}
	}

	async function saveListeningState(completed = false, keepalive = false) {
		const item = listeningItem;
		if (!item?.audio_id || item.category === 'audiobook' || !audio || !Number.isFinite(audio.duration) || audio.duration <= 0) return;
		const status = completed ? 'played' : audio.currentTime > 0 ? 'in_progress' : 'unplayed';
		try {
			await fetch(`/api/audio/items/${item.audio_id}/listening`, {
				method: 'PUT', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ position_seconds: completed ? audio.duration : audio.currentTime, duration_seconds: audio.duration, status, completed }),
				keepalive
			});
		} catch {
			// Listening state is best-effort and retries on the next checkpoint.
		}
	}

	function startListeningCheckpoints(item: AudioQueueItem) {
		if (listeningInterval) clearInterval(listeningInterval);
		listeningItem = item;
		listeningInterval = setInterval(() => {
			if (!audio || audio.paused || audio.ended) return;
			void saveListeningState(false);
		}, 30_000);
	}

	function hasPendingAudioRestore(): boolean {
		return pendingSeek !== null || pendingSeekPercent !== null;
	}

	function flushUnloadProgress() {
		if (progress && audio && !hasPendingAudioRestore() && Number.isFinite(audio.duration) && audio.duration > 0) {
			void progress.checkpoint({
				readerMode: 'audio',
				percent: (audio.currentTime / audio.duration) * 100,
				locator: { type: 'audio_time', seconds: audio.currentTime, duration: audio.duration }
			});
			void progress.end(true);
		} else if (progress) {
			void progress.end(true);
		} else if (listeningItem) {
			void saveListeningState(false, true);
		}
	}

	async function endProgress(reachedEnd = false) {
		if (listeningInterval) clearInterval(listeningInterval);
		listeningInterval = null;
		const controller = progress;
		progress = null;
		if (!controller) { await saveListeningState(reachedEnd); listeningItem = null; return; }
		if (audio && !hasPendingAudioRestore() && Number.isFinite(audio.duration) && audio.duration > 0) {
			await controller.checkpoint({
				readerMode: 'audio',
				percent: reachedEnd ? 100 : (audio.currentTime / audio.duration) * 100,
				locator: { type: 'audio_time', seconds: audio.currentTime, duration: audio.duration },
				reachedEnd
			});
		}
		await controller.end();
		controller.destroy();
	}

	async function startAudiobookProgress(item: AudioQueueItem, token: number): Promise<{ seconds: number; percent: number }> {
		const controller = new ReadingProgressController({
			bookId: item.book_id,
			file: { id: item.file_id, format: item.format },
			channel: 'standard',
			readerMode: 'audio',
			isActivityActive: () => !!audio && !audio.paused && !audio.ended,
			idleTimeoutMs: null,
			allowBackgroundPlayback: true
		});
		const position = await controller.start();
		if (token !== prepareToken) {
			await controller.end();
			controller.destroy();
			return { seconds: 0, percent: 0 };
		}
		progress = controller;
		const legacy = readingPositionAsLegacy(position, 'audio');
		controller.startPeriodicCheckpoint(() => {
			if (!audio || audio.paused || audio.ended || hasPendingAudioRestore() || !Number.isFinite(audio.duration) || audio.duration <= 0) return null;
			return {
				readerMode: 'audio',
				percent: (audio.currentTime / audio.duration) * 100,
				locator: { type: 'audio_time', seconds: audio.currentTime, duration: audio.duration }
			};
		});
		return {
			seconds: Number(legacy?.seconds) || 0,
			percent: Number(position?.percent) || 0
		};
	}

	async function prepareCurrent(autoplay: boolean, forceRestart = false) {
		if (!audio) return;
		const token = ++prepareToken;
		const item = currentItem();
		const source = item ? item.stream_url || `/api/books/${item.book_id}/file?file_id=${item.file_id}` : '';
		const keepPrimedPlayback = !forceRestart && !!item && autoplay && audio.getAttribute('src') === source && !audio.paused;
		sleepChapterEnd = null;
		await endProgress();
		if (token !== prepareToken) return;
		if (!keepPrimedPlayback) audio.pause();
		pendingSeek = null;
		pendingSeekPercent = null;
		lastMediaPositionSecond = -1;
		updateMediaSessionMetadata(item);
		update((state) => ({ ...state, isPlaying: false, isLoading: !!item, currentTime: 0, duration: 0, error: '' }));
		void loadCurrentContext(item);
		if (!item) {
			audio.removeAttribute('src');
			audio.load();
			return;
		}
		if (item.unavailable) {
			audio.removeAttribute('src');
			audio.load();
			update((state) => ({ ...state, isLoading: false, error: 'This queued file is currently unavailable.' }));
			return;
		}
		try {
			await checkReaderDelivery(source);
			if (token !== prepareToken || currentItem()?.id !== item.id) return;
		} catch (failure) {
			if (token !== prepareToken || currentItem()?.id !== item.id) return;
			audio.removeAttribute('src');
			audio.load();
			update((state) => ({ ...state, isLoading: false, error: failure instanceof Error ? failure.message : 'Unable to reach the library. Check your connection and try again.' }));
			return;
		}
		const speed = item.playback_speed ?? (item.category === 'music' ? get(readerSettings).audio.musicPlaybackSpeed : get(readerSettings).audio.playbackSpeed);
		update((state) => ({ ...state, playbackSpeed: speed }));
		if (!item.category || item.category === 'audiobook') {
			const restored = await startAudiobookProgress(item, token);
			if (token !== prepareToken) return;
			if (forceRestart) {
				pendingSeek = 0;
				pendingSeekPercent = null;
			} else if (restored.seconds > 0) {
				pendingSeek = restored.seconds;
				pendingSeekPercent = null;
			} else if (restored.percent > 0 && restored.percent < 100) {
				pendingSeek = null;
				pendingSeekPercent = restored.percent;
			} else {
				pendingSeek = null;
				pendingSeekPercent = null;
			}
		} else {
			pendingSeek = forceRestart || (item.category === 'music' && autoplay) ? 0 : Number(item.position_seconds) || 0;
			pendingSeekPercent = null;
			startListeningCheckpoints(item);
		}
		if (token !== prepareToken) return;
		if (keepPrimedPlayback) {
			if (Number.isFinite(audio.duration) && audio.duration > 0) {
				if (pendingSeek !== null && pendingSeek > 0 && pendingSeek < audio.duration) {
					audio.currentTime = pendingSeek;
				} else if (pendingSeekPercent !== null && pendingSeekPercent > 0 && pendingSeekPercent < 100) {
					audio.currentTime = (pendingSeekPercent / 100) * audio.duration;
				}
				pendingSeek = null;
				pendingSeekPercent = null;
			}
			audio.playbackRate = speed;
			update((state) => ({ ...state, isPlaying: true, isLoading: audio?.readyState === 0, currentTime: audio?.currentTime ?? 0, duration: Number.isFinite(audio?.duration) ? audio!.duration : state.duration }));
			return;
		}
		audio.src = source;
		audio.playbackRate = speed;
		audio.load();
		if (autoplay) {
			try {
				await audio.play();
			} catch (error) {
				if (token !== prepareToken) return;
				update((state) => ({ ...state, isLoading: false, error: error instanceof Error ? error.message : 'Playback could not start' }));
			}
		}
	}

	function configureAudioElement() {
		if (audioConfigured) return;
		ensureAudioElement();
		audioConfigured = true;
		unsubscribeSettings?.();
		unsubscribeSettings = readerSettings.subscribe((settings) => {
			const volume = Math.max(0, Math.min(1, Number(settings.audio.volume ?? 1)));
			const muted = Boolean(settings.audio.muted);
			const item = currentItem();
			const speed = item?.playback_speed ?? (item?.category === 'music' ? settings.audio.musicPlaybackSpeed : settings.audio.playbackSpeed);
			if (volume > 0) volumeBeforeMute = volume;
			if (audio) {
				audio.playbackRate = speed;
				audio.volume = volume;
				audio.muted = muted;
			}
			update((state) => ({ ...state, playbackSpeed: speed, volume, muted }));
		});
		setMediaSessionAction('play', () => void togglePlay());
		setMediaSessionAction('pause', () => audio?.pause());
		setMediaSessionAction('previoustrack', () => void previous());
		setMediaSessionAction('nexttrack', () => void next());
		setMediaSessionAction('seekbackward', (details) => skip(-(details.seekOffset || get(readerSettings).audio.skipBackward)));
		setMediaSessionAction('seekforward', (details) => skip(details.seekOffset || get(readerSettings).audio.skipForward));
		setMediaSessionAction('seekto', (details) => {
			if (details.seekTime !== undefined) seek(details.seekTime);
		});
		if (browser) {
			window.addEventListener('pagehide', flushUnloadProgress);
			window.addEventListener('beforeunload', flushUnloadProgress);
			document.addEventListener('visibilitychange', () => {
				if (document.visibilityState === 'hidden' && listeningItem && audio && !audio.paused) {
					void saveListeningState(false, true);
				}
			});
		}
	}

	function handleLoadedMetadata() {
		if (!audio) return;
		if (Number.isFinite(audio.duration) && audio.duration > 0) {
			if (pendingSeek !== null && pendingSeek > 0 && pendingSeek < audio.duration) {
				audio.currentTime = pendingSeek;
			} else if (pendingSeekPercent !== null && pendingSeekPercent > 0 && pendingSeekPercent < 100) {
				audio.currentTime = (pendingSeekPercent / 100) * audio.duration;
			}
		}
		pendingSeek = null;
		pendingSeekPercent = null;
		update((state) => ({ ...state, duration: Number.isFinite(audio?.duration) ? audio!.duration : 0, currentTime: audio?.currentTime ?? 0, isLoading: false }));
		syncMediaSessionPosition(true);
	}

	function handleTimeUpdate() {
		if (!audio) return;
		update((state) => ({ ...state, currentTime: audio?.currentTime ?? 0, duration: Number.isFinite(audio?.duration) ? audio!.duration : state.duration }));
		const state = get({ subscribe });
		if (state.sleepMode === 'chapter') {
			if (sleepChapterEnd === null && state.chapters.length > 0) {
				sleepChapterEnd = resolveChapterSleepEnd(state.chapters, audio.currentTime);
			}
			if (sleepChapterEnd !== null && audio.currentTime >= sleepChapterEnd - 0.15) {
				audio.pause();
				clearSleepTimer();
			}
		}
		syncMediaSessionPosition();
	}

	function handlePlaying() {
		update((state) => ({ ...state, isPlaying: true, isLoading: false, error: '' }));
		if (browser && 'mediaSession' in navigator) navigator.mediaSession.playbackState = 'playing';
	}

	function handlePause() {
		update((state) => ({ ...state, isPlaying: false }));
		if (browser && 'mediaSession' in navigator) navigator.mediaSession.playbackState = 'paused';
		if (progress && audio && !hasPendingAudioRestore() && Number.isFinite(audio.duration) && audio.duration > 0) {
			void progress.checkpoint({
				readerMode: 'audio',
				percent: (audio.currentTime / audio.duration) * 100,
				locator: { type: 'audio_time', seconds: audio.currentTime, duration: audio.duration }
			});
		}
		if (!progress) void saveListeningState(false);
	}

	function handleWaiting() {
		update((state) => ({ ...state, isLoading: true }));
	}

	function handleError() {
		update((state) => ({ ...state, isLoading: false, isPlaying: false, error: 'This audio file could not be played.' }));
	}

	async function setCurrent(itemID: number, autoplay = true) {
		try {
			const response = await requestQueue('/current', { method: 'PUT', body: JSON.stringify({ item_id: itemID }) });
			applyQueue(response);
			if (get({ subscribe }).shuffleEnabled) {
				shuffleRemaining = shuffleRemaining.filter((id) => id !== itemID);
				if (shuffleHistory[shuffleHistory.length - 1] !== itemID) shuffleHistory.push(itemID);
			}
			await prepareCurrent(autoplay);
		} catch (error) {
			update((state) => ({ ...state, error: error instanceof Error ? error.message : 'Unable to select audio' }));
		}
	}

	async function playBook(bookID: number, fileID?: number) {
		ensureAudioElement();
		if (audio && fileID) {
			const source = `/api/books/${bookID}/file?file_id=${fileID}`;
			if (audio.getAttribute('src') !== source) {
				audio.src = source;
				audio.load();
			}
			update((state) => ({ ...state, isLoading: true, error: '' }));
			void audio.play().catch(() => undefined);
		}
		await initialize();
		try {
			const response = await requestQueue('/items', {
				method: 'POST',
				body: JSON.stringify({ book_id: bookID, file_id: fileID, placement: get({ subscribe }).items.length ? 'next' : 'append', make_current: true })
			});
			applyQueue(response);
			update((state) => ({ ...state, expanded: true, dismissed: false }));
			await prepareCurrent(true);
		} catch (error) {
			update((state) => ({ ...state, error: error instanceof Error ? error.message : 'Unable to play audio', expanded: true, dismissed: false }));
		}
	}

	async function addToQueue(bookID: number, fileID?: number, placement: 'append' | 'next' = 'append') {
		await initialize();
		const before = get({ subscribe });
		const duplicate = before.items.find((item) => fileID ? item.file_id === fileID : item.book_id === bookID);
		if (duplicate && get(readerSettings).audio.confirmQueueDuplicates) {
			const confirmed = await requestDuplicateConfirmation(duplicate.title);
			if (!confirmed) return false;
		}
		const hadCurrent = before.currentItemId !== null;
		try {
			applyQueue(await requestQueue('/items', {
				method: 'POST',
				body: JSON.stringify({ book_id: bookID, file_id: fileID, placement, make_current: false, allow_duplicate: !!duplicate })
			}));
			update((state) => ({ ...state, dismissed: false }));
			if (!hadCurrent) await prepareCurrent(false);
			return true;
		} catch (error) {
			update((state) => ({ ...state, error: error instanceof Error ? error.message : 'Unable to add audio to the queue' }));
			return false;
		}
	}

	async function addBooksToQueue(bookIDs: number[]) {
		await initialize();
		if (bookIDs.length === 0) return { addedCount: 0, skippedCount: 0, failed: false };
		try {
			const response = await requestQueue('/items/bulk', {
				method: 'POST',
				body: JSON.stringify({ book_ids: bookIDs })
			}) as QueueResponse & { added_count?: number; skipped_count?: number };
			applyQueue(response);
			update((state) => ({ ...state, expanded: true, queueOpen: true, dismissed: false, error: '' }));
			if (audio && !audio.getAttribute('src') && response.current_item_id) await prepareCurrent(false);
			return { addedCount: response.added_count ?? 0, skippedCount: response.skipped_count ?? 0, failed: false };
		} catch (error) {
			update((state) => ({ ...state, error: error instanceof Error ? error.message : 'Unable to add selected audio', expanded: true, dismissed: false }));
			return { addedCount: 0, skippedCount: bookIDs.length, failed: true };
		}
	}

	async function replaceQueue(audioIDs: number[]) {
		await initialize();
		if (audioIDs.length === 0) return false;
		try {
			const response = await requestQueue('/replace', { method: 'PUT', body: JSON.stringify({ audio_ids: audioIDs }) });
			applyQueue(response);
			update((state) => ({ ...state, expanded: true, queueOpen: true, activePanel: 'queue', dismissed: false, error: '' }));
			await prepareCurrent(true);
			return true;
		} catch (error) {
			update((state) => ({ ...state, error: error instanceof Error ? error.message : 'Unable to replace audio queue' }));
			return false;
		}
	}

	async function togglePlay() {
		if (!audio) return;
		if (audio.paused) {
			const item = currentItem();
			if (item && (!item.category || item.category === 'audiobook') && !progress) {
				void startAudiobookProgress(item, prepareToken);
			} else if (item && item.category && item.category !== 'audiobook' && !listeningInterval) {
				startListeningCheckpoints(item);
			}
			try {
				await audio.play();
			} catch (error) {
				update((state) => ({ ...state, error: error instanceof Error ? error.message : 'Playback could not start' }));
			}
		} else {
			audio.pause();
		}
	}

	function seek(seconds: number) {
		if (!audio || !Number.isFinite(audio.duration)) return;
		audio.currentTime = Math.max(0, Math.min(audio.duration, seconds));
		handleTimeUpdate();
	}

	function skip(delta: number) {
		if (audio) seek(audio.currentTime + delta);
	}

	async function next() {
		const state = get({ subscribe });
		if (state.shuffleEnabled) {
			if (!shuffleRemaining.length && state.repeatMode === 'all') resetShuffleTraversal(state);
			if (shuffleRemaining.length) {
				const randomIndex = Math.floor(Math.random() * shuffleRemaining.length);
				const [nextID] = shuffleRemaining.splice(randomIndex, 1);
				await setCurrent(nextID);
				return;
			}
			if (state.repeatMode === 'all' && state.items.some((item) => !item.unavailable)) {
				await prepareCurrent(true);
				return;
			}
			audio?.pause();
			seek(0);
			return;
		}
		const index = state.items.findIndex((item) => item.id === state.currentItemId);
		let nextItem = state.items.slice(index + 1).find((item) => !item.unavailable);
		if (!nextItem && state.repeatMode === 'all') nextItem = state.items.find((item) => !item.unavailable);
		if (nextItem) await setCurrent(nextItem.id);
		else {
			audio?.pause();
			seek(0);
		}
	}

	async function handleEnded() {
		await endProgress(true);
		const state = get({ subscribe });
		if (state.sleepMode === 'track' || state.sleepMode === 'chapter') {
			clearSleepTimer();
			update((value) => ({ ...value, isPlaying: false, currentTime: value.duration }));
			return;
		}
		if (state.repeatMode === 'one') {
			await prepareCurrent(true, true);
		} else if (get(readerSettings).audio.autoAdvance || state.repeatMode === 'all') {
			await next();
		} else {
			update((value) => ({ ...value, isPlaying: false, currentTime: value.duration }));
		}
	}

	async function retryCurrent() {
		if (!currentItem()) return;
		await prepareCurrent(true);
	}

	async function previous() {
		if (audio && audio.currentTime > 5) {
			seek(0);
			return;
		}
		const state = get({ subscribe });
		if (state.shuffleEnabled && shuffleHistory.length > 1) {
			const currentID = shuffleHistory.pop();
			if (currentID !== undefined && !shuffleRemaining.includes(currentID)) shuffleRemaining.push(currentID);
			await setCurrent(shuffleHistory[shuffleHistory.length - 1]);
			return;
		}
		const index = state.items.findIndex((item) => item.id === state.currentItemId);
		let previousItem = state.items.slice(0, index).reverse().find((item) => !item.unavailable);
		if (!previousItem && state.repeatMode === 'all') previousItem = [...state.items].reverse().find((item) => !item.unavailable);
		if (previousItem) await setCurrent(previousItem.id);
		else seek(0);
	}

	async function remove(itemID: number) {
		const wasCurrent = get({ subscribe }).currentItemId === itemID;
		const wasPlaying = !!audio && !audio.paused;
		try {
			applyQueue(await requestQueue(`/items/${itemID}`, { method: 'DELETE' }));
			if (wasCurrent) await prepareCurrent(wasPlaying && get({ subscribe }).currentItemId !== null);
		} catch (error) {
			update((state) => ({ ...state, error: error instanceof Error ? error.message : 'Unable to remove queue item' }));
		}
	}

	async function clear() {
		try {
			applyQueue(await requestQueue('', { method: 'DELETE' }));
			await prepareCurrent(false);
		} catch (error) {
			update((state) => ({ ...state, error: error instanceof Error ? error.message : 'Unable to clear audio queue' }));
		}
	}

	async function move(itemID: number, direction: -1 | 1) {
		const state = get({ subscribe });
		const from = state.items.findIndex((item) => item.id === itemID);
		const to = from + direction;
		if (from < 0 || to < 0 || to >= state.items.length) return;
		const reordered = [...state.items];
		[reordered[from], reordered[to]] = [reordered[to], reordered[from]];
		update((value) => ({ ...value, items: reordered }));
		try {
			applyQueue(await requestQueue('/reorder', { method: 'PUT', body: JSON.stringify({ item_ids: reordered.map((item) => item.id) }) }));
		} catch (error) {
			update((value) => ({ ...value, items: state.items, error: error instanceof Error ? error.message : 'Unable to reorder queue' }));
		}
	}

	function setPlaybackSpeed(speed: number) {
		const normalized = Math.max(0.5, Math.min(3, speed));
		if (audio) audio.playbackRate = normalized;
		const item = currentItem();
		if (item?.category === 'music') readerSettings.updateAudio({ musicPlaybackSpeed: normalized });
		else if (item?.audio_id) {
			void fetch(`/api/audio/items/${item.audio_id}/speed`, { method: 'PUT', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ speed: normalized }) });
		} else readerSettings.updateAudio({ playbackSpeed: normalized });
		update((state) => ({
			...state,
			playbackSpeed: normalized,
			items: state.items.map((entry) => {
				const sameAudiobook = item?.category === 'audiobook' && entry.category === 'audiobook' && entry.book_id === item.book_id;
				const samePodcast = item?.category === 'podcast' && !!item.show_title?.trim() && entry.category === 'podcast' && entry.show_title?.trim().toLowerCase() === item.show_title.trim().toLowerCase();
				return entry.id === state.currentItemId || sameAudiobook || samePodcast
					? { ...entry, playback_speed: entry.category === 'music' ? null : normalized }
					: entry;
			})
		}));
		syncMediaSessionPosition(true);
	}

	function openPanel(panel: AudioPlayerPanel) {
		const state = get({ subscribe });
		const nextOpen = state.activePanel === panel ? !state.queueOpen : true;
		update((value) => ({ ...value, expanded: true, queueOpen: nextOpen, activePanel: panel, dismissed: false }));
		if (nextOpen && panel !== 'queue') void loadCurrentContext();
	}

	async function addBookmark(label = '') {
		const item = currentItem();
		if (!item?.audio_id || !audio) return;
		const response = await fetch(`/api/audio/items/${item.audio_id}/bookmarks`, { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ seconds: audio.currentTime, label }) });
		if (response.ok) await loadCurrentContext(item);
	}

	async function deleteBookmark(bookmarkID: number) {
		const item = currentItem();
		if (!item?.audio_id) return;
		const response = await fetch(`/api/audio/items/${item.audio_id}/bookmarks/${bookmarkID}`, { method: 'DELETE', credentials: 'same-origin' });
		if (response.ok) await loadCurrentContext(item);
	}

	async function renameBookmark(bookmarkID: number, label: string) {
		const item = currentItem();
		if (!item?.audio_id) return;
		const response = await fetch(`/api/audio/items/${item.audio_id}/bookmarks/${bookmarkID}`, { method: 'PUT', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ label }) });
		if (response.ok) await loadCurrentContext(item);
	}

	function setVolume(volume: number) {
		const normalized = Math.max(0, Math.min(1, volume));
		if (normalized > 0) volumeBeforeMute = normalized;
		if (audio) {
			audio.volume = normalized;
			if (normalized > 0 && audio.muted) audio.muted = false;
		}
		readerSettings.updateAudio({ volume: normalized, muted: normalized > 0 ? false : get(readerSettings).audio.muted });
		update((state) => ({ ...state, volume: normalized, muted: normalized > 0 ? false : state.muted }));
	}

	function toggleMute() {
		const state = get({ subscribe });
		if (state.muted || state.volume === 0) {
			const volume = state.volume > 0 ? state.volume : volumeBeforeMute;
			if (audio) {
				audio.volume = volume;
				audio.muted = false;
			}
			readerSettings.updateAudio({ volume, muted: false });
			update((value) => ({ ...value, volume, muted: false }));
			return;
		}
		if (audio) audio.muted = true;
		readerSettings.updateAudio({ muted: true });
		update((value) => ({ ...value, muted: true }));
	}

	function expand(queueOpen = false) {
		update((state) => ({ ...state, expanded: true, queueOpen: queueOpen || state.queueOpen, dismissed: false }));
	}

	function minimize() {
		update((state) => ({ ...state, expanded: false, queueOpen: false }));
	}

	function toggleQueue() {
		update((state) => ({ ...state, expanded: true, queueOpen: state.activePanel === 'queue' ? !state.queueOpen : true, activePanel: 'queue', dismissed: false }));
	}

	function dismiss() {
		audio?.pause();
		void endProgress(false);
		update((state) => ({ ...state, expanded: false, queueOpen: false, dismissed: true }));
	}

	return {
		subscribe,
		initialize,
		handleLoadedMetadata,
		handleTimeUpdate,
		handlePlaying,
		handlePause,
		handleWaiting,
		handleError,
		handleEnded: () => void handleEnded(),
		playBook,
		addToQueue,
		addBooksToQueue,
		replaceQueue,
		setCurrent,
		togglePlay,
		seek,
		skip,
		next,
		previous,
		remove,
		clear,
		move,
		setShuffleEnabled,
		toggleShuffle,
		cycleRepeatMode,
		resolveDuplicatePrompt,
		setPlaybackSpeed,
		setVolume,
		toggleMute,
		setSleepTimer,
		setSleepMode,
		openPanel,
		addBookmark,
		deleteBookmark,
		renameBookmark,
		retryCurrent,
		expand,
		minimize,
		toggleQueue,
		dismiss,
		reset: () => {
			prepareToken += 1;
			initializedPromise = null;
			duplicatePromptResolver?.(false);
			duplicatePromptResolver = null;
			shuffleRemaining = [];
			shuffleHistory = [];
			progress?.destroy();
			progress = null;
			audio?.pause();
			audio?.removeAttribute('src');
			audio?.load();
			clearSleepTimer();
			if (listeningInterval) clearInterval(listeningInterval);
			listeningInterval = null;
			listeningItem = null;
			updateMediaSessionMetadata(null);
			set(initialState);
		}
	};
}

export const audioPlayer = createAudioPlayerStore();
