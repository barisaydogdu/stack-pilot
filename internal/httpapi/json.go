package httpapi

import (
	"encoding/json"
	"net/http"
)

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func Error(w http.ResponseWriter, status int, code, message string, fields map[string]string) {
	detail := map[string]any{"code": code, "message": message}
	if len(fields) > 0 {
		detail["fields"] = fields
	}
	JSON(w, status, map[string]any{"error": detail})
}
