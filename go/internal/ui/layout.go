package ui

// The "New layout" switch (phase 20a, decisions.md 2026-11-06): the new screens are built next
// to the current ones and shown only while the switch is on. It is saved, so the choice
// survives a restart; off (the default) shows the current screens unchanged.

// NewLayout tells whether the new layout is shown.
func (a *App) NewLayout() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.newLayout
}

// SetNewLayout turns the new layout on or off and remembers the choice.
func (a *App) SetNewLayout(on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.newLayout = on
	return a.saveState()
}
