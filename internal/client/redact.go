package client

import (
	"encoding/json"
	"strings"

	"github.com/piellick/hikube-cli/internal/ojson"
)

// masked replaces a secret in the debug log.
const masked = "********"

// secretWords are looked for in the names of JSON fields, lower-cased and
// without separators. A field whose name contains one of them, and everything
// below it, is masked in the debug log: the API returns kubeconfigs, S3
// credentials and database passwords, and a debug log ends up in tickets and
// CI output.
var secretWords = []string{
	"password", "passwd", "secret", "token", "credential", "kubeconfig",
	"privatekey", "clientkey", "accesskey", "apikey", "userdata",
}

var separators = strings.NewReplacer("_", "", "-", "", ".", "", " ", "")

func secretField(name string) bool {
	name = separators.Replace(strings.ToLower(name))
	for _, word := range secretWords {
		if strings.Contains(name, word) {
			return true
		}
	}
	return false
}

// redactBody returns a request or response body fit for the debug log: the
// values of the fields that look like secrets are masked. A body that is not
// JSON, or that has no such field, is returned as it is.
func redactBody(body []byte) []byte {
	doc, err := ojson.Decode(body)
	if err != nil {
		return body
	}
	doc, changed := mask(doc, false)
	if !changed {
		return body
	}
	out, err := ojson.Marshal(doc, "")
	if err != nil {
		return []byte(masked)
	}
	return out
}

// mask replaces the strings and numbers found under a secret field and
// reports whether it changed anything. Empty strings, booleans and nulls are
// kept: they give nothing away and help to see what was sent.
func mask(v any, secret bool) (any, bool) {
	switch x := v.(type) {
	case *ojson.Map:
		changed := false
		for _, key := range x.Keys() {
			child, _ := x.Get(key)
			if repl, ok := mask(child, secret || secretField(key)); ok {
				x.Set(key, repl)
				changed = true
			}
		}
		return x, changed
	case []any:
		changed := false
		for i := range x {
			if repl, ok := mask(x[i], secret); ok {
				x[i] = repl
				changed = true
			}
		}
		return x, changed
	case string:
		if secret && x != "" {
			return masked, true
		}
	case json.Number:
		if secret {
			return masked, true
		}
	}
	return v, false
}
