package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hokasta-service/internal/config"
	"hokasta-service/internal/providers"
	"hokasta-service/internal/security"
	"hokasta-service/internal/services"
	"hokasta-service/internal/store"
)

type ctxKey string

const tenantCtxKey ctxKey = "tenant_id"

type Server struct {
	cfg   *config.Config
	st    *store.Store
	reg   *providers.Registry
	ruc   *services.ContribuyenteService
	tc    *services.TCService
	mux   *http.ServeMux
}

func New(cfg *config.Config, st *store.Store, reg *providers.Registry) *Server {
	s := &Server{
		cfg: cfg, st: st, reg: reg,
		ruc: services.NewContribuyente(st, reg, cfg),
		tc:  services.NewTC(st, reg),
		mux: http.NewServeMux(),
	}
	s.mux.HandleFunc("GET /health", s.health)
	s.mux.HandleFunc("GET /v1/proveedores", s.proveedores)
	s.mux.HandleFunc("GET /v1/ruc/{ruc}", s.getRUC)
	s.mux.HandleFunc("POST /v1/ruc/{ruc}/refresh", s.refreshRUC)
	s.mux.HandleFunc("GET /v1/ruc/{ruc}/extras", s.getExtras)
	s.mux.HandleFunc("GET /v1/ruc/{ruc}/full", s.getFull)
	s.mux.HandleFunc("GET /v1/dni/{dni}", s.getDNI)
	s.mux.HandleFunc("GET /v1/tc/sunat/{fecha}", s.getTCSunat)
	s.mux.HandleFunc("GET /v1/tc/sbs/{fecha}", s.getTCSBS)
	s.mux.HandleFunc("POST /v1/tc/sunat/refresh", s.refreshTCSunat)
	return s
}

func (s *Server) Handler() http.Handler { return s.authMiddleware(s.mux) }

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{
		"estado": "ok", "servicio": "hokasta-service", "version": "0.1.0"})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, codigo, mensaje string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"codigo": codigo, "mensaje": mensaje}})
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}
		secret := ""
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			secret = strings.TrimSpace(auth[7:])
		} else if v := r.Header.Get("X-API-Key"); v != "" {
			secret = v
		}
		if !s.cfg.RequireAPIKey {
			if secret != "" {
				if key := security.Autenticar(r.Context(), s.st, secret); key != nil {
					r = r.WithContext(context.WithValue(r.Context(), tenantCtxKey, key.TenantID))
				}
			}
			next.ServeHTTP(w, r)
			return
		}
		if secret == "" {
			writeError(w, 401, "API_KEY_REQUERIDA", "Falta la API key (Authorization: Bearer hk_...)")
			return
		}
		key := security.Autenticar(r.Context(), s.st, secret)
		if key == nil {
			writeError(w, 401, "API_KEY_INVALIDA", "La API key no existe, fue revocada o expiró")
			return
		}
		scope := ""
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/tc"):
			scope = "tc:read"
		case strings.HasPrefix(r.URL.Path, "/v1/dni"):
			scope = "documento:read"
		case strings.HasPrefix(r.URL.Path, "/v1/ruc"):
			scope = "ruc:read"
		}
		if scope != "" && !security.TieneScope(key, scope) {
			writeError(w, 403, "SIN_PERMISO", "La API key no tiene permiso "+scope)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), tenantCtxKey, key.TenantID))
		next.ServeHTTP(w, r)
	})
}

func tenantDe(r *http.Request) string {
	if v := r.Header.Get("X-Tenant-Id"); v != "" {
		return v
	}
	if v, ok := r.Context().Value(tenantCtxKey).(string); ok {
		return v
	}
	return ""
}

func (s *Server) mapError(w http.ResponseWriter, err error, codigoNoEncontrado string) {
	var perr *providers.ProveedorError
	switch {
	case errors.Is(err, services.ErrRUCInvalido):
		writeError(w, 400, "RUC_INVALIDO", "RUC con formato o dígito verificador inválido")
	case errors.Is(err, services.ErrDNIInvalido):
		writeError(w, 400, "DNI_INVALIDO", "El DNI debe tener 8 dígitos")
	case errors.Is(err, services.ErrMonedaNoSoportada):
		writeError(w, 400, "MONEDA_NO_SOPORTADA", "MVP TC: solo USD")
	case errors.Is(err, providers.ErrNoEncontrado):
		writeError(w, 404, codigoNoEncontrado, err.Error())
	case errors.As(err, &perr):
		writeError(w, 502, "PROVEEDOR_NO_DISPONIBLE", perr.Mensaje)
	default:
		writeError(w, 502, "PROVEEDOR_NO_DISPONIBLE", err.Error())
	}
}

func (s *Server) proveedores(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, s.reg.Catalogo())
}

func (s *Server) getRUC(w http.ResponseWriter, r *http.Request) {
	maxEdad, errq := parseMaxEdad(r)
	if errq != nil {
		writeError(w, 400, "PARAMETRO_INVALIDO", "max_edad_horas debe ser numérico")
		return
	}
	forzar := r.URL.Query().Get("refresh") == "true"
	data, meta, err := s.ruc.Obtener(r.Context(), r.PathValue("ruc"), tenantDe(r), maxEdad, forzar)
	if err != nil {
		s.mapError(w, err, "NO_ENCONTRADO")
		return
	}
	writeJSON(w, 200, map[string]any{"data": data, "meta": meta})
}

func (s *Server) getFull(w http.ResponseWriter, r *http.Request) {
	maxEdad, errq := parseMaxEdad(r)
	if errq != nil {
		writeError(w, 400, "PARAMETRO_INVALIDO", "max_edad_horas debe ser numérico")
		return
	}
	forzar := r.URL.Query().Get("refresh") == "true"
	data, meta, err := s.ruc.ObtenerFull(r.Context(), r.PathValue("ruc"), tenantDe(r), maxEdad, forzar)
	if err != nil {
		s.mapError(w, err, "NO_ENCONTRADO")
		return
	}
	writeJSON(w, 200, map[string]any{"data": data, "meta": meta})
}

func (s *Server) refreshRUC(w http.ResponseWriter, r *http.Request) {
	data, meta, err := s.ruc.Obtener(r.Context(), r.PathValue("ruc"), tenantDe(r), nil, true)
	if err != nil {
		s.mapError(w, err, "NO_ENCONTRADO")
		return
	}
	writeJSON(w, 200, map[string]any{"data": data, "meta": meta})
}

func (s *Server) getDNI(w http.ResponseWriter, r *http.Request) {
	data, meta, err := s.ruc.BuscarDNI(r.Context(), r.PathValue("dni"), tenantDe(r))
	if err != nil {
		s.mapError(w, err, "SIN_RUC_VINCULADO")
		return
	}
	writeJSON(w, 200, map[string]any{"data": data, "meta": meta})
}

func (s *Server) getExtras(w http.ResponseWriter, r *http.Request) {
	secciones, meta, err := s.ruc.ObtenerExtras(r.Context(), r.PathValue("ruc"), tenantDe(r))
	if err != nil {
		s.mapError(w, err, "NO_ENCONTRADO")
		return
	}
	data := map[string]any{"ruc": r.PathValue("ruc")}
	for k, v := range secciones {
		data[k] = v
	}
	writeJSON(w, 200, map[string]any{"data": data, "meta": meta})
}

func parseMaxEdad(r *http.Request) (*time.Duration, error) {
	v := r.URL.Query().Get("max_edad_horas")
	if v == "" {
		return nil, nil
	}
	h, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return nil, err
	}
	d := time.Duration(h * float64(time.Hour))
	return &d, nil
}

func fechaValida(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func (s *Server) getTCSunat(w http.ResponseWriter, r *http.Request) {
	fecha := r.PathValue("fecha")
	if !fechaValida(fecha) {
		writeError(w, 400, "FECHA_INVALIDA", "La fecha debe ser YYYY-MM-DD")
		return
	}
	data, meta, err := s.tc.ObtenerSunat(r.Context(), fecha, "USD")
	if err != nil {
		s.mapError(w, err, "NO_ENCONTRADO")
		return
	}
	writeJSON(w, 200, map[string]any{"data": data, "meta": meta})
}

func (s *Server) getTCSBS(w http.ResponseWriter, r *http.Request) {
	fecha := r.PathValue("fecha")
	if !fechaValida(fecha) {
		writeError(w, 400, "FECHA_INVALIDA", "La fecha debe ser YYYY-MM-DD")
		return
	}
	data, meta, err := s.tc.ObtenerSBS(r.Context(), fecha, "USD")
	if err != nil {
		s.mapError(w, err, "NO_ENCONTRADO")
		return
	}
	writeJSON(w, 200, map[string]any{"data": data, "meta": meta})
}

func (s *Server) refreshTCSunat(w http.ResponseWriter, r *http.Request) {
	anio, err1 := strconv.Atoi(r.URL.Query().Get("anio"))
	mes, err2 := strconv.Atoi(r.URL.Query().Get("mes"))
	if err1 != nil || err2 != nil || mes < 1 || mes > 12 {
		writeError(w, 400, "PARAMETRO_INVALIDO", "anio y mes (1-12) son requeridos")
		return
	}
	n, err := s.tc.RefrescarSunatMes(r.Context(), anio, mes)
	if err != nil {
		s.mapError(w, err, "NO_ENCONTRADO")
		return
	}
	writeJSON(w, 200, map[string]any{
		"data": map[string]any{"anio": anio, "mes": mes, "filas_actualizadas": n},
		"meta": map[string]any{"proveedor": "sunat", "fuente": "proveedor:sunat",
			"consultado_at": nil, "stale": false, "edad_segundos": nil},
	})
}
