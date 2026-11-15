export interface ComicTap {
	x: number;
	y: number;
	time: number;
	pointerType: string;
}

// Use event timestamps, so delayed callbacks after a suspended tab cannot make
// widely separated physical taps appear simultaneous.
export function isComicDoubleTap(previous: ComicTap | null, next: ComicTap): boolean {
	return previous !== null && next.pointerType === previous.pointerType &&
		next.time > previous.time && next.time - previous.time < 280 &&
		Math.hypot(next.x - previous.x, next.y - previous.y) < 32;
}

export function isComicShortTap(startTime: number, endTime: number, moved: boolean): boolean {
	return !moved && endTime >= startTime && endTime - startTime <= 350;
}
