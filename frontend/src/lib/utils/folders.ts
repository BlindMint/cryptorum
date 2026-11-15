export interface FolderRoot { id: string; name: string; path: string; available: boolean; }
export interface FolderLibrary { id: number; name: string; paths: string[]; }
export interface FolderCatalog {
	file_id: number; book_id: number; format: string; title: string; cover_path: string; cover_updated_on: number;
	status: string; percent: number; library_id: number; library_name: string;
}
export interface FolderEntry {
	name: string; path: string; kind: 'directory' | 'file'; size: number; modified_at: number; format: string;
	link?: boolean; unavailable?: boolean; supported: boolean; root_id: string; root_name: string; catalog?: FolderCatalog;
}
export interface FolderPage { entries: FolderEntry[]; total: number; has_more: boolean; truncated: boolean; unreadable: number; }
export function folderHref(root?: string, path = '', view = 'list'): string {
	const params = new URLSearchParams();
	if (root) params.set('root', root);
	if (path && path !== '.') params.set('path', path);
	if (view === 'grid') params.set('view', view);
	return `/folders${params.size ? `?${params}` : ''}`;
}
export function parentFolder(path: string): string { return path.split('/').slice(0, -1).join('/'); }
export function folderEntryKey(entry: Pick<FolderEntry, 'root_id' | 'path'>): string { return `${entry.root_id}:${entry.path}`; }
export function selectedBookIds(entries: FolderEntry[]): number[] {
	return [...new Set(entries.filter(entry => !entry.unavailable && entry.catalog).map(entry => entry.catalog!.book_id))];
}
export function pathWithin(base: string, value: string): boolean {
	base = base.replace(/\/+$/, '');
	return value === base || value.startsWith(`${base}/`);
}
export function coveringLibraries(libraries: FolderLibrary[], absolutePaths: string[]): FolderLibrary[] {
	if (!absolutePaths.length) return [];
	return libraries.filter(library => absolutePaths.every(path => library.paths.some(base => pathWithin(base, path))))
		.sort((a, b) => Math.max(...b.paths.map(path => path.length)) - Math.max(...a.paths.map(path => path.length)) || a.name.localeCompare(b.name));
}
export function formatFolderSize(bytes: number): string {
	if (bytes < 1024) return `${bytes} B`;
	const units = ['KiB', 'MiB', 'GiB', 'TiB'];
	let value = bytes / 1024, unit = 0;
	while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit++; }
	return `${value.toFixed(value >= 10 ? 0 : 1)} ${units[unit]}`;
}
