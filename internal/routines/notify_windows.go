//go:build windows

package routines

// No-op: both toast options need a user-installed module or CGO.
var DefaultNotifier Notifier = noopNotifier
