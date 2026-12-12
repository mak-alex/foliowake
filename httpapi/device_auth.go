package httpapi

import (
	"crypto/subtle"
	"errors"
	"net/http"

	"libreshelf/catalog"
)

const (
	deviceInviteRoute  = "POST /api/v1/auth/device-invites"
	deviceRedeemRoute  = "POST /api/v1/auth/device-redeem"
	deviceConnectRoute = "POST /api/v1/auth/device-connect"
	deviceListRoute    = "GET /api/v1/auth/devices"
	deviceRevokeRoute  = "POST /api/v1/auth/devices/{id}/revoke"
)

func (h *handler) registerDeviceAuth(mux *http.ServeMux) {
	mux.HandleFunc(deviceConnectRoute, func(w http.ResponseWriter, r *http.Request) {
		if !h.canRegisterFamily(r) {
			authError(w, http.StatusForbidden, "device_connect_unavailable", errors.New("подключение без пароля доступно в приложении по защищённому адресу домашнего сервера"))
			return
		}
		var input struct {
			Token string `json:"token"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if err := decode(w, r, &input); err != nil {
			failure(w, err)
			return
		}
		if !h.throttle.acquire(r) {
			profileThrottled(w)
			return
		}
		defer h.throttle.release()
		if input.Token != "" && subtle.ConstantTimeCompare([]byte(input.Token), []byte(h.auth().Token)) == 1 {
			authError(w, http.StatusBadRequest, "invalid_device_token", catalog.ErrDeviceToken)
			return
		}
		value, err := h.app.Catalog.ConnectDevice(r.Context(), input.Token)
		switch {
		case errors.Is(err, catalog.ErrDeviceToken):
			authError(w, http.StatusBadRequest, "invalid_device_token", err)
		case errors.Is(err, catalog.ErrDeviceRevoked):
			authError(w, http.StatusForbidden, "device_revoked", err)
		case err != nil:
			profileUnavailable(w)
		default:
			respond(w, value)
		}
	})
	mux.HandleFunc(deviceInviteRoute, func(w http.ResponseWriter, r *http.Request) {
		value, err := h.app.Catalog.CreateDeviceInvite(r.Context())
		result(w, value, err)
	})
	mux.HandleFunc(deviceRedeemRoute, func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Invite string `json:"invite"`
			Token  string `json:"token"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if err := decode(w, r, &input); err != nil {
			failure(w, err)
			return
		}
		if !h.throttle.acquire(r) {
			profileThrottled(w)
			return
		}
		defer h.throttle.release()
		if input.Token != "" && subtle.ConstantTimeCompare([]byte(input.Token), []byte(h.auth().Token)) == 1 {
			authError(w, http.StatusBadRequest, "invalid_invite", catalog.ErrProfileInvite)
			return
		}
		value, err := h.app.Catalog.RedeemDeviceInvite(r.Context(), input.Invite, input.Token)
		switch {
		case errors.Is(err, catalog.ErrProfileInvite):
			authError(w, http.StatusBadRequest, "invalid_invite", err)
		case errors.Is(err, catalog.ErrDeviceToken):
			authError(w, http.StatusBadRequest, "invalid_device_token", err)
		case err != nil:
			profileUnavailable(w)
		default:
			respond(w, value)
		}
	})
	mux.HandleFunc(deviceListRoute, func(w http.ResponseWriter, r *http.Request) {
		value, err := h.app.Catalog.DeviceProfiles(r.Context())
		result(w, value, err)
	})
	mux.HandleFunc(deviceRevokeRoute, func(w http.ResponseWriter, r *http.Request) {
		err := h.app.Catalog.RevokeDeviceProfile(r.Context(), r.PathValue("id"))
		result(w, map[string]bool{"ok": true}, err)
	})
}
