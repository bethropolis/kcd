// Package macbridge drives macOS IOBluetooth through purego without cgo.
//
// The package is split into untagged files with testable policy and lifecycle
// helpers, and darwin-only files that load frameworks, register an Objective-C
// delegate, and own a dedicated CFRunLoop thread. Every IOBluetooth class,
// selector, and C symbol is a candidate name until native macOS evidence is
// recorded; the Darwin files mark each one explicitly.
package macbridge
