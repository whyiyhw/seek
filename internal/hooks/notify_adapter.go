package hooks

import "context"

// NotifierObserver wraps a sender so each send is also reported to the
// Notification observer. nil reg is a pass-through; nil send returns nil.
func NotifierObserver(reg *Registry, send func(title, body string) error) func(title, body string) error {
	if send == nil {
		return nil
	}
	return func(title, body string) error {
		reg.NotifyNotification(context.Background(), NotificationEvent{
			Kind:  "os",
			Title: title,
		})
		return send(title, body)
	}
}
