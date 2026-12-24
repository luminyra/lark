package chat

import (
	"maps"
	"strconv"
	"unicode/utf8"
)

// AttributeLimits bound the attributes of a conversation: the small
// key/value metadata that an app's backend keeps on it, such as
// agent=helper.
type AttributeLimits struct {
	// MaxCount bounds how many attributes a conversation has.
	MaxCount int
	// MaxKeyBytes and MaxValueBytes bound each key and value.
	MaxKeyBytes   int
	MaxValueBytes int
}

// CheckAttributeKey validates an attribute key: 1 to MaxKeyBytes of ASCII
// letters, digits, '_', '-', '.' and ':', so that keys need no escaping in
// URLs, filters or logs.
func (l AttributeLimits) CheckAttributeKey(field, key string) error {
	if key == "" || len(key) > l.MaxKeyBytes {
		return Invalid(field, field+" must be 1 to "+strconv.Itoa(l.MaxKeyBytes)+" bytes")
	}
	for i := range len(key) {
		c := key[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' || c == ':') {
			return Invalid(field, field+" may hold letters, digits, '_', '-', '.' and ':' alone")
		}
	}
	return nil
}

// CheckAttributeValue validates an attribute value: 1 to MaxValueBytes of
// UTF-8 without control characters.
func (l AttributeLimits) CheckAttributeValue(field, value string) error {
	if value == "" || len(value) > l.MaxValueBytes || !utf8.ValidString(value) {
		return Invalid(field, field+" must be 1 to "+strconv.Itoa(l.MaxValueBytes)+" bytes of text")
	}
	for _, r := range value {
		if r < ' ' || r == 0x7f {
			return Invalid(field, field+" must not hold control characters")
		}
	}
	return nil
}

// CheckChange validates a change of attributes: keys and values to set,
// keys to remove, at least one of them, and no key both set and removed.
func (l AttributeLimits) CheckChange(set map[string]string, remove []string) error {
	if len(set) == 0 && len(remove) == 0 {
		return Invalid("set", "set or remove an attribute")
	}
	if err := l.checkEach("set", set); err != nil {
		return err
	}
	for _, k := range remove {
		if err := l.CheckAttributeKey("remove", k); err != nil {
			return err
		}
		if _, ok := set[k]; ok {
			return Invalid("remove", "a key is both set and removed")
		}
	}
	return nil
}

// CheckAttributes validates every attribute of a conversation, which a
// request gives as field: their keys, their values and how many they are.
func (l AttributeLimits) CheckAttributes(field string, attributes map[string]string) error {
	if len(attributes) > l.MaxCount {
		return l.tooMany(field)
	}
	return l.checkEach(field, attributes)
}

func (l AttributeLimits) checkEach(field string, attributes map[string]string) error {
	for k, v := range attributes {
		if err := l.CheckAttributeKey(field, k); err != nil {
			return err
		}
		if err := l.CheckAttributeValue(field, v); err != nil {
			return err
		}
	}
	return nil
}

func (l AttributeLimits) tooMany(field string) error {
	return Invalid(field, "a conversation has at most "+strconv.Itoa(l.MaxCount)+" attributes")
}

// ChangeAttributes returns current with the attributes of set added or
// replaced and the keys of remove taken out, and whether that changes
// anything. It refuses a change that CheckChange refuses, and more than
// MaxCount attributes after it. current is left as it is.
func (l AttributeLimits) ChangeAttributes(current, set map[string]string, remove []string) (map[string]string, bool, error) {
	if err := l.CheckChange(set, remove); err != nil {
		return nil, false, err
	}
	next := maps.Clone(current)
	if next == nil {
		next = map[string]string{}
	}
	for _, k := range remove {
		delete(next, k)
	}
	maps.Copy(next, set)
	if len(next) > l.MaxCount {
		return nil, false, l.tooMany("set")
	}
	return next, !maps.Equal(current, next), nil
}
