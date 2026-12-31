// A card's activity events.

package core

// Event is one entry of a card's activity log.
type Event struct {
	At    string `json:"at"`
	Actor Actor  `json:"actor"`
	Kind  string `json:"kind"` // created | reorder | comment | close | status | edit | pick | release | renew | fail | pass | block | merge | rules | link | queue | unqueue | reply
	Text  string `json:"text"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
}

// EventRef is the part of one event a card carries outside its activity log.
type EventRef struct {
	At    string `json:"at"`
	Actor Actor  `json:"actor"`
	Text  string `json:"text,omitempty"`
}
