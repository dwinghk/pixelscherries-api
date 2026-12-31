package httpserver

import (
	"encoding/json"
	"net/http"
)

type ErrorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

type ErrorEnvelope struct {
	Error ErrorDetail `json:"error"`
}

func writeJSONBytes(w http.ResponseWriter, status int, payload []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

// WriteJSON marshals v before writing any headers, then writes it as the body.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	payload, err := json.Marshal(v)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	writeJSONBytes(w, status, payload)
}

// WriteData writes {"data": data} with the given status.
func WriteData(w http.ResponseWriter, status int, data any) {
	payload, err := json.Marshal(struct {
		Data any `json:"data"`
	}{Data: data})
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	writeJSONBytes(w, status, payload)
}

// WriteError writes the standard error envelope, including the request id from r's context.
func WriteError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	requestID := ""
	if r != nil {
		requestID = RequestIDFromContext(r.Context())
	}
	payload, err := json.Marshal(ErrorEnvelope{
		Error: ErrorDetail{Code: code, Message: message, RequestID: requestID},
	})
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	writeJSONBytes(w, status, payload)
}
