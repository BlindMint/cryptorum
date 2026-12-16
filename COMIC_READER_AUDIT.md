# Comic reader audit

The shared comic reader handles CBZ, CBR, CB7, and CBT page images.

## Changes

- Added pointer pinch zoom and horizontal swipe navigation in paginated mode.
  Zoomed pages can be dragged; fit-width pages retain vertical scrolling.
  Ctrl/Command-wheel changes image zoom instead of turning pages.
  Selecting a fit mode resets zoom.
- Persisted one page-size preference from both the toolbar and settings; it
  applies immediately and on reopening.
- Kept spread images side by side on mobile, removed the gap that exceeded
  the available grid width, and allocated fit-page columns by image aspect.
- Corrected odd spread pairing and navigation between spread boundaries.
  RTL/manga mode reverses the visual order.
- Required a matching pointer down before a center tap and suppressed taps
  after a pinch. Removed the top bar transform animation during visibility changes.
- Excluded settings inputs from global keyboard shortcuts and let oversized
  pages scroll without the wheel turning pages.
- Corrected progress-track coordinate mapping to include both endpoints.
- Enabled CB7 and CBT using the existing external archive extraction path.
  Packaged installations include 7z; local installations need a compatible
  extraction tool (7z supports these formats).

## Validation and limits

Browser regression checks used three synthetic images with different aspect
ratios at desktop and mobile viewport sizes. Checked reopening with fit width,
spread bounds, center taps, Ctrl-wheel zoom, swipe navigation and two-pointer
pinch events. These are automated Chromium checks, not physical-device testing.

Backend regression tests create ZIP, TAR and 7z archives, check page counts,
natural ordering and extracted page bytes. CBR listing output is covered for
unrar, 7z and bsdtar. A real RAR fixture was not available for end-to-end CBR
extraction testing; this path uses the existing CBR extractor.

Long-strip/infinite mode keeps native one-finger scrolling; pinch zoom is handled inside the comic content, keeping browser scale and navigation bars unchanged.
The stored panel-view, spread-handling and transition-sound fields have no
reader implementation or exposed controls; they are not verified features.
PDF comics use the separate PDF reader and are outside this archive-reader audit.

## Preference scope

The headerless reader settings panel and app Settings use the same global
comic defaults. Page size, scroll mode, reading direction and page spread use
single-select chips. The reader shows page spread only in paginated mode.

“Remember reading settings for this comic” snapshots page size, scroll mode,
reading direction, spread and strip width for the current book ID. Subsequent
reading changes affect that override. Appearance and interface behavior remain
global. “Use global defaults” removes the snapshot immediately.

Overrides are part of the existing reader-settings JSON, saved locally and
through the backend settings endpoint; no database migration is required.
Legacy manga mode becomes right-to-left reading direction. The former opening
size preference is folded into page size, and unused legacy Auto choices map
to fit-page / spread off.

Validation includes store tests for scope, persistence and migration, plus
mobile Chromium checks for chips, cross-comic isolation, reopening, shared
appearance and removing overrides.

## Continuous scroll directions

Infinite Scroll is vertical; Long Strip is horizontal. Horizontal strips honor
right-to-left reading direction, track progress along the horizontal axis and
align thumbnail/progress seeks with the page's leading edge. Vertical mouse
wheel input moves along a horizontal strip; native horizontal trackpad/touch
scrolling remains available. Fit changes preserve the relative position within
the current image on either axis.

## Completion and seeking

Continuous strips mark the final page complete at the scroll boundary (including
negative RTL horizontal offsets), provided the final image is loaded. A strip
without overflow requires all its images to be loaded before this boundary rule
applies. A final paginated spread also reports completion.

Dragging the progress slider updates its thumb, label and accessible value
immediately without navigating every intermediate page. Releasing commits one
seek without a long smooth scroll. The selected page stays authoritative briefly
while images settle; wheel or pointer interaction returns control immediately.
Late image loads during normal reading no longer force a page-top jump.
Nearby pages load eagerly, placeholder aspect ratios reserve space, and scroll
page tracking runs at most once per animation frame.

Validation: scroll-boundary regression cases, plus mobile Chromium with 40 pages
and delayed image responses for immediate drag feedback, stable seeks, completion
and returning to manual scroll.


## Mobile pinch isolation

The comic reader prevents browser-level pinch zoom within its own surface and
handles two-finger touch zoom on comic content in every scroll mode. Navigation
bars and settings remain unscaled. Native one-finger scrolling remains enabled
for continuous strips, including RTL horizontal scrolling. Content dimensions
are measured in pixels so percentage sizing cannot cancel the image zoom.
Pinch midpoint positioning and Ctrl/Command-wheel use the same content-only
zoom path; the application-wide viewport configuration remains unchanged.

Validated with trusted Chromium mobile touch gestures for paginated, vertical,
horizontal and RTL modes, checking image growth, invariant visualViewport.scale
and navigation-bar dimensions, plus native one-finger scrolling. A physical
Android tablet was not available for this check.

## Paginated carousel

Paginated reading renders adjacent viewport-sized frames in a horizontal
carousel instead of replacing the current image. Pointer-driven touch swipes
and mouse dragging expose adjacent pages during movement; arrows, edge taps and
keyboard navigation animate to a snap point. Progress seeks remain immediate.
Reduced-motion preferences disable page-turn animation.

Odd spreads pair pages 1–2, 3–4, etc.; even spreads leave the cover alone and
pair 2–3, 4–5, etc. Rendering, navigation, completion and seeking share this
grouping. Single final pages remain valid snap frames.

Zoom and panning stay inside the active frame with snap navigation suspended.
Controls remain outside scrolling/zoomed content. Horizontal Long Strip remains
free-scrolling and centers shorter images within the visible viewport,
including when zoomed out.

Validation includes grouping/RTL snap regression tests, trusted mobile swipes
with adjacent pages visible before release, edge-tap animation, cover/spread
navigation, progress completion, fixed arrow bounds, mouse drag, keyboard
navigation, zoom isolation, reduced motion and Long Strip centering.

## RTL progress controls

Both comic progress tracks follow reading direction. RTL fills originate at
right, and thumb, hover marker and tooltip mirror with them. Pointer seeks use
the actual track bounds with the logical beginning at right and end at left.
Left/right slider keys follow physical reading direction; Home/End select the
logical beginning/end. Labels retain their own text direction. Other readers
keep the shared progress component's default LTR direction.

## Arrow visibility and consecutive swipes

Global comic interface preferences expose separate desktop and mobile page-arrow
switches in the reader and app Settings. Desktop defaults on; mobile (viewport
width up to 768px) defaults off. These preferences remain global when a comic
has saved reading choices and use the existing local/backend settings storage.

Horizontal page swipes use pointer dragging with native vertical scrolling.
A new gesture cancels the running animation at the visible position and uses
its pending destination as the base for the next page turn. CSS snapping stays
disabled during the drag and its release glide, then resumes at rest. This
avoids browser snap ownership swallowing a second swipe or jumping on touch-down.
Each swipe still advances at most one page group. Wide pages pan inside their
frame, and pinch zoom retains its separate gesture handling.

Validation: preference migration/persistence tests, Svelte checks, production
build, and trusted Chromium mobile touch checks interrupting at 70% and 90% of
the snap distance in both LTR and RTL, verifying continuous touch-down position
and arrival at the following page. Pinch still zooms content without scaling the
browser. Physical-device feel still needs user feedback.

## Release glide

Page releases use one interruptible animation driven by animation frames with a
cubic ease-out. Release speed determines the duration, bounded to 140–420ms.
This avoids browser smooth scrolling easing in from rest after an active drag.
Scroll-end events cannot finish or restart the animation while it is running;
CSS snapping resumes only at the destination. Reduced motion remains immediate.

Validation: numerical trajectory tests cover monotonic deceleration, endpoints,
RTL and reverse motion, and fast-flick duration. Chromium frame samples confirm
steadily decreasing release speed in LTR and RTL. Late-glide interruption and
pinch-isolation checks also pass.

## Mihon-inspired reader improvements

The reader now separates individual page loading from archive-opening failures.
A failed page keeps its frame and offers a local Retry button; background image
failures leave the active page and controls usable. Completion requires all
pages in the final spread to load and decode successfully. Page state is scoped
to the current book, and stale decode completions are ignored.

Pagination assigns image sources to a small window around the active/visible
frame, retaining the departing frame through a glide. Continuous reading uses
an intersection observer plus a small seek/current-page window. Known dimensions
remain as placeholders when a distant image is released. Thumbnail sources are
assigned only while the Pages drawer is open. This bounds assigned image sources,
not the browser's independently managed decoded-image cache.

Double-tap zoom and pan-before-turn are enabled by default. Double taps zoom
around the tapped point and return to fit; single taps wait 280ms to distinguish
the gesture. Pinch and anchored wheel zoom continue to scale content only.
Navigation pans enlarged pages with overlap before turning at the boundary.
Physical left/right keys follow the image; up/down, Space and vertical wheel
navigation follow reading order, including RTL.

Reader and app Settings share controls for four tap layouts (left/right, edges,
one-handed, menu only), double-tap zoom, pan-before-turn, animation, hidden-bar
page count and image-only grayscale/inversion. The tap guide renders the same
normalized regions used for hit testing. Gap and viewport-step controls appear
for continuous modes; spread controls appear for pagination. Vertical continuous
reading can be gapless, and tap/key navigation advances 75% of the viewport by
default instead of jumping across an entire tall image. A tap that stops recent
scrolling does not also toggle controls.

Wide source images stand alone within odd/even spreads by default; pairing
continues after the wide page without dropping or duplicating source pages.
Optional automatic landscape spreads are off by default. Image shape changes
are committed when the pager is idle so late image loads do not regroup a drag.

Reading choices resolve from global defaults, then an optional exact-series-name
snapshot, then an explicit per-comic snapshot. Existing per-comic snapshots are
preserved; missing new fields inherit defaults. Gap, wide-page handling and
landscape spread choices join the existing reading fields. Interface preferences
remain global. Both new scopes use the existing reader-settings JSON and backend
sync; no schema migration is required.

Near the end of a series issue, the reader resolves the next available comic in
the same series/library using the existing server navigation order. A small Next
issue control appears only after the final displayed pages are ready. Continuing
requires an explicit click; issues are never skipped or marked read automatically.
The Page actions menu offers download and native file sharing when supported,
with copying the authenticated page link as a fallback.

Snap targets now use actual frame rectangles, preserving fractional viewport
widths rather than multiplying rounded clientWidth values. This prevents the
few-pixel drift that exposed the next frame after settling. The existing
monotonic release glide remains, and a new gesture invalidates any queued older
alignment command before taking control.

Validation: 108 Vitest cases, Svelte/TypeScript checks and production build.
The standalone Chromium regression script covers local retry, background errors,
source windows, deferred thumbnails, zoom/pan, guides, final-page and final-spread
readiness, interrupted and reversed glides, RTL, fractional frame widths, wide
pages, gapless viewport steps, series persistence/navigation and desktop/mobile
page-size geometry. Run from frontend with:

```bash
python3 scripts/comic-reader-browser.py
```

It uses Python's standard library, Chromium and chromedriver, starts isolated
mock API/Vite/WebDriver services, and closes its session/services afterwards.
Physical-device testing remains outstanding. Source-image splitting, automatic
border crop, tiled/strip image generation and a GPU renderer are deferred; they
need separate source-page/progress or image-pipeline work and are not exposed as
working controls. The implementation uses the reviewed interaction ideas rather
than copying Mihon's Kotlin code.

## Comic settings presentation — 2026-11-13

Removed the reader's save/share page menu and its unused component. The top bar
now slides and fades with the same 220 ms easing as the bottom navigation bar;
both respect reduced-motion preferences.

The reader settings drawer now has three keyboard-accessible tabs: Reading,
Display, and Controls. A compact expandable scope section retains global,
series, and per-comic defaults. Boolean settings use consistent right-aligned
switches, also reused by the shared comic options in app Settings. The drawer
ends above the bottom navigation bar so the last option remains accessible.

Browser checks cover switches with mouse and keyboard, arrow/Home/End tab
navigation, Escape/focus restoration, saved scopes and options after reload,
tap-zone preview, matching bar transitions, reduced motion, and light/dark
layouts at 320 and 400 pixels. Reader content stays fixed when bars toggle.

### Reader tab consistency — 2026-11-13

Comic, EPUB, PDF, and speed-reader settings now use the shared `ReaderTabs`
component. Its selected/hover text colors, 2 px underline, and 160 ms slide match
the primary Settings menu. The EPUB contents/bookmarks/search icon tabs use the
same behavior. One indicator moves between tabs rather than separate underlines
fading in and out. Resize/font measurements maintain alignment; reduced motion
and keyboard navigation are supported without triggering reader page shortcuts.

Browser checks sampled underline positions during moves in both directions and
verified 160 ms transitions, selected colors, keyboard selection, alignment at
320/400/1280 px, light theme, and reduced-motion behavior.

### Series-first settings (current behavior)

The reader starts with global defaults and applies only the changed values saved
for the comic’s metadata series. Every settings tab has one “Update global
defaults” switch, off whenever a comic opens; ordinary changes automatically save
to the series. Explicit global changes clear conflicting values in the open
series while preserving other series. “Reset series to defaults” removes that
series’s overrides. Comics without series metadata keep changes only for the
reading session unless global saving is enabled.

Per-comic overrides no longer affect reading. Legacy series snapshots become
sparse overrides, and legacy comic snapshots migrate only when the saved choices
within a series agree and that series has no existing preferences. Conflicting
groups fall back to globals. Failed metadata requests retain the legacy archive
for retry, and migration cannot overwrite series edited during the request.

### Touch tabs and Fit Page sizing

Shared reader tabs now have a 48px minimum tap height. Fit Page normalizes page
aspect-ratio grid weights to use the entire frame; raw fractional weights below
1 previously left unused space and could shrink narrow pages dramatically.
Browser checks use book 16028's 1500×2250 cover in phone and tablet viewports,
plus mixed-aspect spreads in LTR and RTL, with Fit Width and continuous-mode
checks to guard existing behavior.

### Toolbar reset view

The comic toolbar now has one Reset view button instead of sizing shortcuts.
It reapplies the selected Page size, clears transient zoom/pan, and realigns the
current page or spread without writing settings. Infinite Scroll and Long Strip
reset to the current page rather than the beginning of the comic, including RTL.
The PDF reader retains its existing sizing controls.

Reset checks also exposed a continuous-mode Fit Height rule overridden by the
generic page-height style. The fit-specific rule now takes precedence so pages
retain their intended height and can be aligned reliably.

### Persistent page label and first-page continuation

The persistent page number uses white text with a dark stroke and shadow fallback,
with no background pill. Continue Reading now accepts saved standard-reader page,
text locator, or checkpoint timestamp at 0%, while keeping resume-target-only and
speed-only entries out. The first-page comic remains at its accurate percentage
and blocks later Read Next suggestions until finished.

### Reader overlay touch targets and footer clearance

The end-of-series prompt reserves the measured footer height even while controls
are hidden, so showing/hiding chrome does not move its target. Buttons have a
48px minimum height, safe-area/edge spacing, and isolated pointer/click handling;
interacting also clears pending reading taps. It stays hidden behind open reader
panels, and a tall prompt can scroll within the available height.

Comic, EPUB, and PDF sidebars now reserve their own measured footer height.
Their settings bodies can shrink and scroll to the final control with extra
bottom padding. Speed-reader settings also reserve the footer, fit phone widths,
and use a bounded scroll area. Browser checks cover real first-touch series
continuation and every settings tab in phone portrait/landscape and tablet sizes.
