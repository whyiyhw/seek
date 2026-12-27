//go:build !darwin && !linux && !windows

package routines

var DefaultNotifier Notifier = noopNotifier
