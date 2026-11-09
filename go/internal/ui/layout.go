package ui

// The "New layout" switch (phase 20a, decisions.md 2026-11-06): the new screens are built next
// to the current ones. It is saved, so the choice survives a restart. Since phase 20h the new
// layout is the default: only "Back to current layout" saves the current screens ("old").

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
