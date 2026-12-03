package domain

// Secret is a password or token. It prints and marshals as a placeholder, so a
// log line, error or JSON document cannot leak it by accident. Only Reveal
// returns the value, and only drivers and the secret store call it.
type Secret string

const redacted = "[redacted]"

// String implements fmt.Stringer.
func (Secret) String() string { return redacted }

// GoString implements fmt.GoStringer, so %#v is safe too.
func (Secret) GoString() string { return redacted }

// MarshalText keeps the value out of text encodings.
func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// MarshalJSON keeps the value out of JSON.
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// Reveal returns the actual value.
func (s Secret) Reveal() string { return string(s) }

// Empty reports whether there is no value.
func (s Secret) Empty() bool { return s == "" }
