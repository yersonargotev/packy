package catalogstore

import "time"

// SetSettleMargin replaces how long before a check every file of a snapshot
// must have last changed for the check to be recorded, and returns a function
// that restores it.
func SetSettleMargin(margin time.Duration) (restore func()) {
	previous := settleMargin
	settleMargin = margin
	return func() { settleMargin = previous }
}
