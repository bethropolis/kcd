# Issue 012: KCDBar scrollbar appears when panel content overflows

Status: open  
Priority: medium  
Area: KCDBar panel/widget scroll presentation

## User requirement and observed behavior

The user does not want a scrollbar visible in the KCDBar bar/widget. When
notifications or other panel content exceed the available height, a scrollbar
appears. Keep the panel content scrollable, but do not show the scrollbar or
scroll indicator during overflow or while scrolling.

## Source inspection

The main panel content is inside a SwiftUI `ScrollView` in `PanelView.swift`,
and `.scrollIndicators(.hidden)` is already applied to it. The reported native
scrollbar therefore needs investigation beyond simply adding that same
modifier. Check macOS/SwiftUI behavior and any enclosing AppKit `NSScrollView`,
scroller preferences, nested scroll surface, or system setting that may still
draw the indicator. Do not remove the scroll container or break existing scroll
gestures.

## Investigation and fix plan

1. Reproduce with the rebuilt app when notification content exceeds panel
   height, and identify which scroll view draws the visible indicator.
2. Trace the actual `NSScrollView`/SwiftUI hierarchy and scroller configuration
   at runtime. Determine why `.scrollIndicators(.hidden)` does not hide the
   visible scrollbar on the user's macOS version.
3. Hide the vertical indicator for the KCDBar panel/widget at its actual source,
   including overflow, active scrolling, and the macOS “Show scroll bars”
   preference. Keep wheel, trackpad, and accessibility scrolling functional.
4. Scope the change to the KCDBar panel/widget. Do not hide scrollbars globally
   across macOS or alter unrelated scrollable views.
5. Add/update platform-independent coverage for any extracted policy and
   document exact native visual/interaction checks.

## Acceptance checks

- Short and overflowing notification lists show no visible scrollbar.
- Scrolling with mouse wheel and trackpad still works through all panel content.
- The indicator does not flash into view while scrolling or when more content
  arrives.
- The hidden indicator does not block controls, media gestures, or VoiceOver
  navigation.
- No unrelated layout or functionality changes.

## Verification boundary

The visible scroller behavior requires a native macOS check with overflowing
content and more than one system scrollbar preference. Keep this issue open
until the user confirms it stays hidden while content remains scrollable.

## Resolution (code change, native verification pending)

The SwiftUI `ScrollView` already had `.scrollIndicators(.hidden)`, but that
modifier is only a SwiftUI hint. On macOS the backing `NSScrollView` can still
retain a legacy or overlay scroller under the system “Show scroll bars”
preference, especially when content height changes.

Added a small AppKit configurator view inside the panel scroll content. It
locates the actual enclosing `NSScrollView` and disables its vertical and
horizontal scrollers while keeping the scroll view itself intact. It reapplies
the configuration on view attachment and layout so SwiftUI updates cannot
re-enable the indicator.

Scrolling, wheel/trackpad gestures, media horizontal gestures, accessibility,
and content layout are otherwise untouched. No global macOS scrollbar
preference is changed.

Verification: native macOS check with short and overflowing notification lists,
active scrolling, and both “Automatically” and “Always” scrollbar preferences.
The indicator must never appear while content remains scrollable. KCDBar was not
compiled here; Linux-capable checks are the Swift syntax/diff checks only.
