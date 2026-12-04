package ui

import (
	"oxi2ohip/internal/oxi"
)

// checkCards is the card cache of the Check running now (phase 56b): its offline part fills it
// and its online part uses it once, so the cards are read from the files once per Check. It is
// in memory only (hard rule 2) and only for that one Check: dropped when the online part ends,
// when the offline part is stopped or fails, on EndCheck, and on a hotel or folder switch.
// Review and Post never get it.
type checkCards struct {
	cache  *oxi.CardCache
	folder string // absolute export folder of the offline part
	gen    int    // hotel switch count when it was filled
}

// keepCheckCards keeps the offline part's cards for the online part of the same Check.
func (a *App) keepCheckCards(cache *oxi.CardCache, folder string, gen int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.switches != gen {
		return // the hotel changed while the offline part ran
	}
	a.cards = &checkCards{cache: cache, folder: folder, gen: gen}
}

// takeCheckCards hands the cards to the online part and forgets them, so they are used once.
// Cards of another folder or hotel are dropped, never used.
func (a *App) takeCheckCards(folder string, gen int) *oxi.CardCache {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.cards
	a.cards = nil
	if c == nil || c.folder != folder || c.gen != gen {
		return nil
	}
	return c.cache
}

// dropCheckCards forgets the cards; the caller holds a.mu.
func (a *App) dropCheckCards() { a.cards = nil }

// EndCheck is called by Step 2 when a Check ends, however it ended: the cards of an offline
// part that was not followed by an online part (offline only, Stop, unreadable files) go.
func (a *App) EndCheck() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.dropCheckCards()
}
