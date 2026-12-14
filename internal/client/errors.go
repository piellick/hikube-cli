package client

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// Error codes shared by all services (see the API description).
const (
	CodeInvalidToken     = 10001
	CodePermissionDenied = 10002
	CodeKeyCheckDown     = 10004
	CodeAdmissionPolicy  = 10005
	CodeInvalidMask      = 10006
	CodeRateLimited      = 10008
)

// APIError is an error response of the Hikube API.
type APIError struct {
	Operation  string
	StatusCode int
	Code       int64 // precise error code, 0 when the response carries none
	Message    string
	RequestID  string
	Details    []json.RawMessage
}

// CodeLabel returns the error code, or the HTTP status when there is none.
func (e *APIError) CodeLabel() string {
	if e.Code != 0 {
		return strconv.FormatInt(e.Code, 10)
	}
	return "HTTP " + strconv.Itoa(e.StatusCode)
}

// Error words the failure like the AWS CLI does.
func (e *APIError) Error() string {
	return fmt.Sprintf("An error occurred (%s) when calling the %s operation: %s", e.CodeLabel(), e.Operation, e.Message)
}

// NotFound reports whether the resource does not exist.
func (e *APIError) NotFound() bool { return e.StatusCode == http.StatusNotFound }

func decodeError(operation string, resp *Response) *APIError {
	e := &APIError{
		Operation:  operation,
		StatusCode: resp.StatusCode,
		RequestID:  resp.Header.Get("X-Request-Id"),
	}
	var body struct {
		RequestID string            `json:"requestId"`
		Code      json.Number       `json:"code"`
		Message   string            `json:"message"`
		Details   []json.RawMessage `json:"details"`
	}
	if err := json.Unmarshal(resp.Body, &body); err == nil {
		if body.RequestID != "" {
			e.RequestID = body.RequestID
		}
		e.Code, _ = body.Code.Int64()
		e.Message = body.Message
		e.Details = body.Details
	}
	if e.Message == "" {
		e.Message = http.StatusText(resp.StatusCode)
		if text := strings.TrimSpace(string(resp.Body)); text != "" && len(text) <= 300 && !strings.HasPrefix(text, "{") {
			e.Message += ": " + text
		}
		if e.Message == "" {
			e.Message = "unexpected response"
		}
	}
	return e
}

// RedirectError is returned when the endpoint answers with a redirect.
// Redirects are never followed: the request carries the API key, which must
// not be sent to an address the user did not configure.
type RedirectError struct {
	Operation  string
	Endpoint   string
	StatusCode int
	Location   string // target of the redirect, may be empty
}

func (e *RedirectError) Error() string {
	target := ""
	if e.Location != "" {
		target = fmt.Sprintf(" to %q", e.Location)
	}
	return fmt.Sprintf("The endpoint %q answered the %s operation with a redirect (HTTP %d)%s. "+
		"Redirects are not followed, so that the API key is only ever sent to the configured endpoint. "+
		"Check the endpoint URL.", e.Endpoint, e.Operation, e.StatusCode, target)
}

// InsecureEndpointError is returned for an endpoint that would carry the API
// key unencrypted to another machine.
type InsecureEndpointError struct {
	Endpoint string
}

func (e *InsecureEndpointError) Error() string {
	return fmt.Sprintf("The endpoint URL %q does not use HTTPS: the API key would be sent unencrypted.", e.Endpoint)
}

// TransportError is a failure to reach the API at all.
type TransportError struct {
	Operation string
	Endpoint  string
	Err       error
}

func (e *TransportError) Error() string {
	return fmt.Sprintf("Could not connect to the endpoint URL %q: %v", e.Endpoint, e.Err)
}

func (e *TransportError) Unwrap() error { return e.Err }
