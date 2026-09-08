package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"goim/internal/auth"
)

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
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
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
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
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
