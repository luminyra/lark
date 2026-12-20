package chats

import "context"

// Attributes returns the attributes of a conversation of the admin's app.
func (s *Service) Attributes(ctx context.Context, admin Admin, id int64) (map[string]string, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	c, err := s.o.Store.Conversation(ctx, admin.App, id)
	if err != nil {
		return nil, err
	}
	if c.Attributes == nil {
		return map[string]string{}, nil
	}
	return c.Attributes, nil
}

// checkFilter validates the attribute filter of a list: both or neither of
// its key and value.
func (s *Service) checkFilter(f *AttributeFilter) error {
	if f == nil {
		return nil
	}
	if err := s.o.Attributes.CheckAttributeKey("attribute_key", f.Key); err != nil {
		return err
	}
	return s.o.Attributes.CheckAttributeValue("attribute_value", f.Value)
}
