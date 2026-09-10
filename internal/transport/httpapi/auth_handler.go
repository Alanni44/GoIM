package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"goim/internal/auth"
)

const maxAuthBodyBytes = 16 * 1024

func decodeAuthRequest(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxAuthBodyBytes)
	decoder := json.NewDecoder(r.Body)
	err := decoder.Decode(target)
	if err == nil {
		var extra any
		err = decoder.Decode(&extra)
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body exceeds 16 KiB")
	} else {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
	}
	return false
}

type authHandler struct {
	service *auth.Service
}

type registerRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
}

func (h *authHandler) register(w http.ResponseWriter, r *http.Request) {
	var request registerRequest
	if !decodeAuthRequest(w, r, &request) {
		return
	}
	user, err := h.service.Register(r.Context(), request.Email, request.Password, request.DisplayName)
	if errors.Is(err, auth.ErrEmailAlreadyRegistered) {
		writeError(w, http.StatusConflict, "email_already_registered", "email already registered")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		User publicUser `json:"user"`
	}{User: newPublicUser(user)})
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (h *authHandler) login(w http.ResponseWriter, r *http.Request) {
	var request loginRequest
	if !decodeAuthRequest(w, r, &request) {
		return
	}
	token, err := h.service.Login(r.Context(), request.Email, request.Password)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid email or password")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Token string `json:"token"`
	}{Token: token})
}

type publicUser struct {
	ID          uint64 `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
}

func newPublicUser(user auth.User) publicUser {
	return publicUser{ID: user.ID, Email: user.Email, DisplayName: user.DisplayName}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
