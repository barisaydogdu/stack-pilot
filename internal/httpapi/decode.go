package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

func Decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(dst)
	if err == nil {
		err = decoder.Decode(new(any))
		if err == io.EOF {
			return true
		}
	}
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		Error(w, 413, "body_too_large", "Request body too large", nil)
	} else {
		Error(w, 400, "invalid_request", "Expected one JSON object with valid fields", nil)
	}
	return false
}
