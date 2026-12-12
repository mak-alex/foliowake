package service

import "time"

const archiveForegroundWindow = 8 * time.Second

// MarkArchiveActivity на ограниченное время отдаёт приоритет интерактивным операциям.
func (a *App) MarkArchiveActivity() {
	until := time.Now().Add(archiveForegroundWindow)
	for latest := a.archiveForeground.Load(); latest == nil || latest.Before(until); latest = a.archiveForeground.Load() {
		if a.archiveForeground.CompareAndSwap(latest, &until) {
			return
		}
	}
}

func (a *App) archiveForegroundUntil() time.Time {
	if until := a.archiveForeground.Load(); until != nil {
		return *until
	}
	return time.Time{}
}
