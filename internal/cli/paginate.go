package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"

	"github.com/spf13/pflag"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/ojson"
)

const (
	flagMaxItems      = "max-items"
	flagStartingToken = "starting-token"
	flagNoPaginate    = "no-paginate"

	// nextTokenKey is the member that carries --starting-token in a truncated
	// output, named as in the AWS CLI.
	nextTokenKey = "NextToken"
)

// paginator walks the pages of a list operation, the way the AWS CLI does:
// every page is read and the items are returned as one list, unless
// --max-items caps them or --no-paginate asks for a single call.
type paginator struct {
	tokenParam string // query parameter of the page token, e.g. "pageToken"
	nextMember string // response member holding the next token
	itemMember string // response member holding the items of a page

	maxItems      string
	startingToken string
	noPaginate    bool
}

// paginatorFor returns a paginator for operations that take a pageToken and
// answer with a nextPageToken and exactly one list, or nil.
func paginatorFor(op *apimodel.Operation) *paginator {
	var token *apimodel.Param
	for _, p := range op.Params {
		if p.Name == "pageToken" && p.In == apimodel.InQuery {
			token = p
		}
	}
	if token == nil || op.Output.Kind() != apimodel.KindStructure {
		return nil
	}
	if next := op.Output.Prop("nextPageToken"); next == nil || next.Kind() != apimodel.KindString {
		return nil
	}
	items := ""
	for _, prop := range op.Output.Properties {
		if prop.Schema.Kind() == apimodel.KindList {
			if items != "" {
				return nil
			}
			items = prop.Name
		}
	}
	if items == "" {
		return nil
	}
	return &paginator{tokenParam: token.Name, nextMember: "nextPageToken", itemMember: items}
}

func (p *paginator) flags(fs *pflag.FlagSet, pageFlag string) {
	if fs.Lookup(flagMaxItems) == nil {
		fs.StringVar(&p.maxItems, flagMaxItems, "", "The total number of items to return. When more are available, the output carries a "+nextTokenKey+" to pass to --"+flagStartingToken+" to continue.")
	}
	if fs.Lookup(flagStartingToken) == nil {
		fs.StringVar(&p.startingToken, flagStartingToken, "", "Where to resume: the "+nextTokenKey+" of a previous output truncated by --"+flagMaxItems+".")
	}
	if fs.Lookup(flagNoPaginate) == nil {
		fs.BoolVar(&p.noPaginate, flagNoPaginate, false, "Send a single request and print the page as the API returns it, nextPageToken included. Implied by --"+pageFlag+".")
	}
}

// resumeToken is what --starting-token carries: the API token of a page and
// how many of its items were already returned.
type resumeToken struct {
	PageToken string `json:"pageToken,omitempty"`
	Skip      int    `json:"skip,omitempty"`
}

func encodeResume(t resumeToken) string {
	data, _ := json.Marshal(t)
	return base64.RawURLEncoding.EncodeToString(data)
}

func decodeResume(s string) (resumeToken, error) {
	var t resumeToken
	data, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		err = json.Unmarshal(data, &t)
	}
	if err != nil || t.Skip < 0 {
		return resumeToken{}, usagef("argument --%s: invalid token %q: pass the %s of a previous output", flagStartingToken, s, nextTokenKey)
	}
	return t, nil
}

// call runs the operation, reading as many pages as needed.
func (p *paginator) call(ctx context.Context, s *session, op *apimodel.Operation, input *ojson.Map) (any, error) {
	manual := p.noPaginate || input.Has(p.tokenParam)
	if manual {
		if p.maxItems != "" || p.startingToken != "" {
			return nil, usagef("--%s and --%s cannot be combined with --%s or --%s", flagMaxItems, flagStartingToken, flagNoPaginate, paramFlag(op, p.tokenParam))
		}
		return s.call(ctx, op, input)
	}
	limit := 0
	if p.maxItems != "" {
		n, err := strconv.Atoi(p.maxItems)
		if err != nil || n < 1 {
			return nil, usagef("argument --%s: expected a positive integer, got %q", flagMaxItems, p.maxItems)
		}
		limit = n
	}
	var start resumeToken
	if p.startingToken != "" {
		t, err := decodeResume(p.startingToken)
		if err != nil {
			return nil, err
		}
		start = t
	}

	var (
		merged *ojson.Map
		items  = []any{}
		token  = start.PageToken
		skip   = start.Skip
		resume string
		seen   = map[string]bool{}
	)
	for {
		in := cloneMap(input)
		if token != "" {
			in.Set(p.tokenParam, token)
		}
		resp, err := s.call(ctx, op, in)
		if err != nil {
			return nil, err
		}
		page, ok := resp.(*ojson.Map)
		if !ok {
			return resp, nil
		}
		v, _ := page.Get(p.itemMember)
		list, _ := v.([]any)
		next, _ := page.Get(p.nextMember)
		nextToken, _ := next.(string)

		offset := min(skip, len(list))
		list = list[offset:]
		skip = 0

		if merged == nil {
			merged = page
		} else {
			mergeMaps(merged, page)
		}

		if limit > 0 && len(items)+len(list) >= limit {
			take := limit - len(items)
			items = append(items, list[:take]...)
			switch {
			case take < len(list):
				resume = encodeResume(resumeToken{PageToken: token, Skip: offset + take})
			case nextToken != "":
				resume = encodeResume(resumeToken{PageToken: nextToken})
			}
			break
		}
		items = append(items, list...)
		if nextToken == "" {
			break
		}
		if seen[nextToken] {
			return nil, failf("the API returned the page token %q twice for the %s operation: stopping", nextToken, op.APIName)
		}
		seen[nextToken] = true
		token = nextToken
	}

	merged.Set(p.itemMember, items)
	merged.Delete(p.nextMember)
	if resume != "" {
		merged.Set(nextTokenKey, resume)
	}
	return merged, nil
}

// mergeMaps adds the map members of a later page, such as partialErrors, to
// those of the first one. Other members are taken from the first page.
func mergeMaps(dst, src *ojson.Map) {
	for _, key := range src.Keys() {
		v, _ := src.Get(key)
		from, ok := v.(*ojson.Map)
		if !ok {
			continue
		}
		cur, _ := dst.Get(key)
		to, ok := cur.(*ojson.Map)
		if !ok {
			dst.Set(key, from)
			continue
		}
		for _, k := range from.Keys() {
			x, _ := from.Get(k)
			to.Set(k, x)
		}
	}
}

func cloneMap(m *ojson.Map) *ojson.Map {
	out := ojson.NewMap()
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		out.Set(k, v)
	}
	return out
}

func paramFlag(op *apimodel.Operation, name string) string {
	for _, p := range op.Params {
		if p.Name == name {
			return p.Flag
		}
	}
	return name
}
