package ledger

// RetentionDays treats a missing value in older preference files as 30 days.
func (p *Prefs) RetentionDays() int {
	if p.LogRetentionDays == 0 {
		return 30
	}
	return min(90, max(1, p.LogRetentionDays))
}
