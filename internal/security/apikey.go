package security

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"

	"hokasta-service/internal/store"
)

const Prefijo = "hk_"

func HashKey(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// Generar crea un secreto hk_ + 43 chars (32 bytes). Solo se muestra al crear la key.
func Generar() (secret, prefix, hash string) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	secret = Prefijo + base64.RawURLEncoding.EncodeToString(b)
	return secret, secret[:12], HashKey(secret)
}

func Crear(ctx context.Context, st *store.Store, tenant, nombre string, scopes []string, dias int) (*store.ApiKey, string, error) {
	secret, prefix, hash := Generar()
	var expira sql.NullString
	if dias > 0 {
		expira = sql.NullString{
			String: time.Now().UTC().AddDate(0, 0, dias).Format(time.RFC3339), Valid: true}
	}
	key := &store.ApiKey{
		ID:        store.NuevoID(),
		TenantID:  tenant,
		Nombre:    nombre,
		KeyPrefix: prefix,
		KeyHash:   hash,
		Scopes:    sql.NullString{String: strings.Join(scopes, ","), Valid: true},
		Activo:    1,
		ExpiraAt:  expira,
		CreadoAt:  sql.NullString{String: time.Now().UTC().Format(time.RFC3339), Valid: true},
	}
	if err := st.CreateApiKey(ctx, key); err != nil {
		return nil, "", err
	}
	return key, secret, nil
}

func Autenticar(ctx context.Context, st *store.Store, secret string) *store.ApiKey {
	if secret == "" || !strings.HasPrefix(secret, Prefijo) {
		return nil
	}
	key, err := st.GetApiKeyByHash(ctx, HashKey(secret))
	if err != nil || key == nil || key.Activo == 0 || key.RevocadoAt.Valid {
		return nil
	}
	if key.ExpiraAt.Valid {
		if t, err := time.Parse(time.RFC3339, key.ExpiraAt.String); err == nil &&
			time.Now().UTC().After(t) {
			return nil
		}
	}
	tocar := true
	if key.UltimoUsoAt.Valid {
		if t, err := time.Parse(time.RFC3339, key.UltimoUsoAt.String); err == nil &&
			time.Since(t) < time.Minute {
			tocar = false
		}
	}
	if tocar {
		_ = st.TouchApiKey(ctx, key.ID)
	}
	return key
}

func TieneScope(key *store.ApiKey, scope string) bool {
	if key == nil {
		return false
	}
	for _, s := range strings.Split(key.Scopes.String, ",") {
		if strings.TrimSpace(s) == scope || strings.TrimSpace(s) == "*" {
			return true
		}
	}
	return false
}

func ScopesDe(key *store.ApiKey) []string {
	if key == nil || !key.Scopes.Valid || key.Scopes.String == "" {
		return nil
	}
	parts := strings.Split(key.Scopes.String, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
