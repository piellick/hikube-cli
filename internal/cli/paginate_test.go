package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// pagedInstances makes the fake API serve n instances the way the Hikube API
// pages a list: everything when neither pageSize nor pageToken is sent,
// otherwise pageSize items (100 by default) per page.
func (h *harness) pagedInstances(n int) {
	h.handler = func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		start, size := 0, n
		if q.Has("pageSize") || q.Has("pageToken") {
			size = 100
		}
		if v := q.Get("pageSize"); v != "" {
			size, _ = strconv.Atoi(v)
		}
		if t := q.Get("pageToken"); t != "" {
			start, _ = strconv.Atoi(strings.TrimPrefix(t, "t"))
		}
		end := min(start+size, n)
		items := make([]map[string]any, 0, end-start)
		for i := start; i < end; i++ {
			items = append(items, map[string]any{"name": fmt.Sprintf("vm-%d", i)})
		}
		next := ""
		if end < n {
			next = fmt.Sprintf("t%d", end)
		}
		body, _ := json.Marshal(map[string]any{
			"totalCount":    n,
			"instances":     items,
			"partialErrors": map[string]string{fmt.Sprintf("vm-%d", start): "page error"},
			"nextPageToken": next,
		})
		reply(w, http.StatusOK, string(body))
	}
}

type pagedOutput struct {
	TotalCount    json.Number `json:"totalCount"`
	Instances     []struct{ Name string }
	PartialErrors map[string]string `json:"partialErrors"`
	NextPageToken *string           `json:"nextPageToken"`
	NextToken     string            `json:"NextToken"`
}

func decodePaged(t *testing.T, out string) pagedOutput {
	t.Helper()
	var p pagedOutput
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	return p
}

func names(p pagedOutput) string {
	var out []string
	for _, i := range p.Instances {
		out = append(out, i.Name)
	}
	return strings.Join(out, ",")
}

func TestPaginationDefaultIsOneRequest(t *testing.T) {
	h := newHarness(t)
	h.pagedInstances(3)
	p := decodePaged(t, h.ok("instance", "list-instances"))
	if names(p) != "vm-0,vm-1,vm-2" || len(h.requests) != 1 || h.last().Query != "" {
		t.Fatalf("got %q in %d requests, last query %q", names(p), len(h.requests), h.last().Query)
	}
}

func TestPaginationPageSizeReadsEveryPage(t *testing.T) {
	h := newHarness(t)
	h.pagedInstances(5)
	p := decodePaged(t, h.ok("instance", "list-instances", "--page-size", "2"))
	if names(p) != "vm-0,vm-1,vm-2,vm-3,vm-4" {
		t.Fatalf("items: %q", names(p))
	}
	if len(h.requests) != 3 {
		t.Fatalf("%d requests, want 3", len(h.requests))
	}
	if q := h.requests[1].Query; q != "pageSize=2&pageToken=t2" {
		t.Fatalf("second request query %q", q)
	}
	if p.NextPageToken != nil || p.NextToken != "" {
		t.Fatalf("a complete list carries no token: %+v", p)
	}
	if p.TotalCount != "5" || len(p.PartialErrors) != 3 {
		t.Fatalf("totalCount %s, partialErrors %v", p.TotalCount, p.PartialErrors)
	}
}

func TestPaginationMaxItemsAndStartingToken(t *testing.T) {
	h := newHarness(t)
	h.pagedInstances(7)
	var got []string
	token := ""
	for i := 0; i < 10; i++ {
		args := []string{"instance", "list-instances", "--page-size", "3", "--max-items", "2"}
		if token != "" {
			args = append(args, "--starting-token", token)
		}
		p := decodePaged(t, h.ok(args...))
		got = append(got, names(p))
		token = p.NextToken
		if token == "" {
			break
		}
	}
	if want := "vm-0,vm-1|vm-2,vm-3|vm-4,vm-5|vm-6"; strings.Join(got, "|") != want {
		t.Fatalf("got %q, want %q", strings.Join(got, "|"), want)
	}
}

func TestPaginationMaxItemsAtPageBoundary(t *testing.T) {
	h := newHarness(t)
	h.pagedInstances(4)
	p := decodePaged(t, h.ok("instance", "list-instances", "--page-size", "2", "--max-items", "2"))
	if names(p) != "vm-0,vm-1" || p.NextToken == "" || len(h.requests) != 1 {
		t.Fatalf("got %q, token %q, %d requests", names(p), p.NextToken, len(h.requests))
	}
	p = decodePaged(t, h.ok("instance", "list-instances", "--starting-token", p.NextToken))
	if names(p) != "vm-2,vm-3" || h.last().Query != "pageToken=t2" {
		t.Fatalf("got %q, query %q", names(p), h.last().Query)
	}
}

func TestPaginationManualModes(t *testing.T) {
	h := newHarness(t)
	h.pagedInstances(5)
	p := decodePaged(t, h.ok("instance", "list-instances", "--page-size", "2", "--no-paginate"))
	if names(p) != "vm-0,vm-1" || p.NextPageToken == nil || *p.NextPageToken != "t2" || len(h.requests) != 1 {
		t.Fatalf("--no-paginate: %+v in %d requests", p, len(h.requests))
	}
	p = decodePaged(t, h.ok("instance", "list-instances", "--page-size", "2", "--page-token", "t2"))
	if names(p) != "vm-2,vm-3" || p.NextPageToken == nil || *p.NextPageToken != "t4" {
		t.Fatalf("--page-token: %+v", p)
	}
}

func TestPaginationUsageErrors(t *testing.T) {
	h := newHarness(t)
	h.pagedInstances(1)
	for _, args := range [][]string{
		{"--max-items", "0"},
		{"--max-items", "x"},
		{"--starting-token", "not-a-token"},
		{"--no-paginate", "--max-items", "1"},
		{"--page-token", "t1", "--starting-token", encodeResume(resumeToken{PageToken: "t1"})},
	} {
		_, stderr, code := h.run(append([]string{"instance", "list-instances"}, args...)...)
		if code != ExitUsage {
			t.Errorf("%v: exit %d, want %d (%s)", args, code, ExitUsage, stderr)
		}
	}
	if len(h.requests) != 0 {
		t.Fatalf("%d requests sent for invalid options", len(h.requests))
	}
}

func TestPaginationStopsOnRepeatedToken(t *testing.T) {
	h := newHarness(t)
	h.respond(http.StatusOK, `{"instances":[{"name":"a"}],"nextPageToken":"same"}`)
	_, stderr, code := h.run("instance", "list-instances", "--page-size", "1")
	if code == ExitOK || !strings.Contains(stderr, "twice") || len(h.requests) != 2 {
		t.Fatalf("exit %d after %d requests: %s", code, len(h.requests), stderr)
	}
}

func TestPaginationOnlyOnPagedOperations(t *testing.T) {
	h := newHarness(t)
	out := h.ok("instance", "list-instances", "help")
	for _, flag := range []string{"--max-items", "--starting-token", "--no-paginate"} {
		if !strings.Contains(out, flag) {
			t.Errorf("list-instances help lacks %s", flag)
		}
	}
	if out := h.ok("instance", "get-instance", "help"); strings.Contains(out, "--max-items") {
		t.Error("get-instance offers --max-items")
	}
}
