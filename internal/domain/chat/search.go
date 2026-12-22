package chat

// SearchField is a text of a message that a search reads.
type SearchField int8

const (
	FieldText         SearchField = 1
	FieldCaption      SearchField = 2
	FieldFileName     SearchField = 3
	FieldFallbackText SearchField = 4
)

// SearchText is a text of a message with the field that holds it.
type SearchText struct {
	Field SearchField
	Text  string
}

// SearchTexts returns the texts of the content that a search reads, in the
// order of their fields, without the empty ones.
func (c Content) SearchTexts() []SearchText {
	var out []SearchText
	add := func(f SearchField, text string) {
		if text != "" {
			out = append(out, SearchText{f, text})
		}
	}
	add(FieldText, c.Text)
	if a := c.Attachment; a != nil {
		add(FieldCaption, a.Caption)
		add(FieldFileName, a.Name)
	}
	if x := c.Custom; x != nil {
		add(FieldFallbackText, x.FallbackText)
	}
	return out
}

// Highlight is a range of a field that a search matched, from Start to End,
// exclusive, in UTF-16 code units.
type Highlight struct {
	Field      SearchField
	Start, End int
}

// Found is a message that a search matched, and where.
type Found struct {
	Message    Message
	Highlights []Highlight
}

// Searchable reports whether a search may find m: a message that a member
// sent and nobody recalled. An edit is found as the message it changed.
func (m Message) Searchable() bool { return m.Kind.Counts() && !m.Recalled }
