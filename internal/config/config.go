package config

import (
	"os"
	"strconv"
	"time"
)

type Config struct {
	DatabaseURL        string
	Addr               string
	RequireAPIKey      bool
	RUCTTL             time.Duration
	HTTPTimeout        time.Duration
	ProveedoresRUC     string
	ProveedoresTCSunat string
	ProveedoresTCSBS   string
	ProveedoresDNI     string
	DecolectaToken     string
	DecolectaBaseURL   string
	SunatRUCBase       string
	SunatTCBase        string
	BCRPBase           string
}

func envBool(key string, def bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func Load() *Config {
	ttlHoras, _ := strconv.ParseFloat(getenv("RUC_TTL_HORAS", "24"), 64)
	timeoutSeg, _ := strconv.Atoi(getenv("HTTP_TIMEOUT", "30"))
	addr := getenv("ADDR", "")
	if addr == "" {
		addr = ":" + getenv("PORT", "8010")
	}
	return &Config{
		DatabaseURL:        os.Getenv("DATABASE_URL"),
		Addr:               addr,
		RequireAPIKey:      envBool("REQUIRE_API_KEY", false),
		RUCTTL:             time.Duration(ttlHoras * float64(time.Hour)),
		HTTPTimeout:        time.Duration(timeoutSeg) * time.Second,
		ProveedoresRUC:     getenv("PROVEEDORES_RUC", "sunat"),
		ProveedoresTCSunat: getenv("PROVEEDORES_TC_SUNAT", "sunat"),
		ProveedoresTCSBS:   getenv("PROVEEDORES_TC_SBS", "bcrp"),
		ProveedoresDNI:     getenv("PROVEEDORES_DNI", ""),
		DecolectaToken:     os.Getenv("DECOLECTA_TOKEN"),
		DecolectaBaseURL:   getenv("DECOLECTA_BASE_URL", "https://api.decolecta.com/v1/reniec/dni"),
		SunatRUCBase:       getenv("SUNAT_RUC_BASE", "https://e-consultaruc.sunat.gob.pe/cl-ti-itmrconsruc/"),
		SunatTCBase:        getenv("SUNAT_TC_BASE", "https://e-consulta.sunat.gob.pe/cl-at-ittipcam/"),
		BCRPBase:           getenv("BCRP_BASE", "https://estadisticas.bcrp.gob.pe/estadisticas/series/api"),
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
