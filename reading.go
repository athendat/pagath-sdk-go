package pagath

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// Readers from the v1 wire format check only what the SDK cannot do without: an object,
// the identity and the dates it converts. Absent optional fields and unknown fields are
// tolerated; business rules are Pagath's.

// decodeObject decodes body into wire, which must be a JSON object.
func decodeObject(body []byte, wire any, what string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return fmt.Errorf("%s must be a JSON object: %w", what, err)
	}
	if fields == nil {
		return fmt.Errorf("%s must be a JSON object, not null", what)
	}
	return json.Unmarshal(body, wire)
}

func requireIdentity(id, reference string) error {
	if id == "" {
		return errors.New("'id' must be a non-empty string")
	}
	if reference == "" {
		return errors.New("'reference' must be a non-empty string")
	}
	return nil
}

var rfc3339Timestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T([01]\d|2[0-3]):[0-5]\d:[0-5]\d(\.\d+)?(Z|[+-]([01]\d|2[0-3]):[0-5]\d)$`)

// requiredTimestamp reads an RFC 3339 timestamp with time and offset and a real
// calendar date (no 2026-02-30).
func requiredTimestamp(name string, value *string) (time.Time, error) {
	if value == nil {
		return time.Time{}, fmt.Errorf("'%s' is required", name)
	}
	return parseTimestamp(name, *value)
}

// optionalTimestamp reads a timestamp that may be absent or null, as the zero time.
func optionalTimestamp(name string, value *string) (time.Time, error) {
	if value == nil {
		return time.Time{}, nil
	}
	return parseTimestamp(name, *value)
}

func parseTimestamp(name, value string) (time.Time, error) {
	if !rfc3339Timestamp.MatchString(value) {
		return time.Time{}, fmt.Errorf("'%s' is not an RFC 3339 timestamp with time and offset: %q", name, value)
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("'%s' is not a real calendar date: %w", name, err)
	}
	return parsed, nil
}
