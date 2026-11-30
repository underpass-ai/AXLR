package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"regexp"
	"strings"

	"github.com/underpass-ai/AXLR/tui/adapters/contract"
)

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{16,128}$`)

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, request string, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message, "request_id": request}})
}

func readJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	contentType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		writeError(w, requestID(r), http.StatusUnsupportedMediaType, "unsupported_media_type", "application/json is required")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var max *http.MaxBytesError
		if errors.As(err, &max) {
			writeError(w, requestID(r), http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds 4 MiB")
		} else {
			writeError(w, requestID(r), http.StatusBadRequest, "invalid_json", "invalid JSON request")
		}
		return false
	}
	// A request's fields are spelled as the contract's: encoding/json
	// would take "Policy" for "policy", the last of two (until 30
	// November 2026, issue #264).
	if structTarget(target) {
		if err := contract.ExactFields(body, target); err != nil {
			writeError(w, requestID(r), http.StatusBadRequest, "invalid_json", "invalid JSON request: "+err.Error())
			return false
		}
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		writeError(w, requestID(r), http.StatusBadRequest, "invalid_json", "invalid JSON request")
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		writeError(w, requestID(r), http.StatusBadRequest, "invalid_json", "trailing JSON data")
		return false
	}
	return true
}

func requireRole(w http.ResponseWriter, r *http.Request, role string) bool {
	if principal(r).Can(role) {
		return true
	}
	writeError(w, requestID(r), http.StatusForbidden, "forbidden", "insufficient role")
	return false
}

func requireKey(w http.ResponseWriter, r *http.Request) (string, bool) {
	key := r.Header.Get("Idempotency-Key")
	if !keyPattern.MatchString(key) {
		writeError(w, requestID(r), http.StatusBadRequest, "invalid_idempotency_key", "Idempotency-Key must be 16–128 safe ASCII characters")
		return "", false
	}
	return key, true
}

// structTarget reports a target that decodes into a struct, whose fields
// readJSON holds to their exact names.
func structTarget(target any) bool {
	typ := reflect.TypeOf(target)
	return typ != nil && typ.Kind() == reflect.Pointer && typ.Elem().Kind() == reflect.Struct
}
