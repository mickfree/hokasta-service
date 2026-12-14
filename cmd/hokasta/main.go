// Hokasta Service — binario único multi-comando.
//
//	hokasta serve [--addr :8010]
//	hokasta keys create --tenant <id> --nombre <n> --scope ruc:read --dias 365
//	hokasta keys list [--tenant <id>]
//	hokasta keys revoke (--id <uuid> | --prefix hk_xxxx)
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"hokasta-service/internal/api"
	"hokasta-service/internal/config"
	"hokasta-service/internal/padron"
	"hokasta-service/internal/providers"
	"hokasta-service/internal/security"
	"hokasta-service/internal/store"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"serve"}
	}
	switch args[0] {
	case "serve":
		if err := runServe(args[1:]); err != nil {
			log.Fatal(err)
		}
	case "keys":
		if err := runKeys(args[1:]); err != nil {
			log.Fatal(err)
		}
	case "padron":
		if err := runPadron(args[1:]); err != nil {
			log.Fatal(err)
		}
	case "help", "-h", "--help":
		printUsage()
	default:
		printUsage()
		fmt.Fprintf(os.Stderr, "\ncomando desconocido: %s\n", args[0])
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Println(`Hokasta Service — middleware multi-proveedor de datos oficiales PE

Uso:
  hokasta serve [--addr :8010]
  hokasta keys create --tenant <id> --nombre <n> [--scope ruc:read] [--dias 365]
  hokasta keys list [--tenant <id>]
  hokasta keys revoke (--id <uuid> | --prefix hk_xxxx)
  hokasta padron sync [--solo todo|padron|anexos|agentes] [--ruc-url <url>] [--anexo-url <url>] [--ruc-file <zip>] [--anexo-file <zip>]

Requiere DATABASE_URL (Postgres). Ver docs/DISENO_V1.md`)
}

func abrirStore(cfg *config.Config) *store.Store {
	st, err := store.Open(cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("no se pudo abrir la BD: %v", err)
	}
	return st
}

func runPadron(args []string) error {
	if len(args) == 0 || args[0] != "sync" {
		return fmt.Errorf("uso: hokasta padron sync [--solo todo|padron|anexos|agentes]")
	}
	fs := flag.NewFlagSet("padron sync", flag.ExitOnError)
	solo := fs.String("solo", "todo", "todo|padron|anexos|agentes")
	rucURL := fs.String("ruc-url", "", "URL del padrón reducido RUC (def. SUNAT)")
	anexoURL := fs.String("anexo-url", "", "URL del padrón de locales anexos (def. SUNAT)")
	rucFile := fs.String("ruc-file", "", "Ruta local al zip del padrón RUC (testing/offline)")
	anexoFile := fs.String("anexo-file", "", "Ruta local al zip del padrón de anexos (testing/offline)")
	_ = fs.Parse(args[1:])

	cfg := config.Load()
	st := abrirStore(cfg)
	syncer := padron.New(st)
	return syncer.Sync(context.Background(), padron.Opciones{
		Solo: *solo, RUCURL: *rucURL, AnexoURL: *anexoURL,
		RUCFile: *rucFile, AnexoFile: *anexoFile,
	})
}

func runServe(args []string) error {
	cfg := config.Load()
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", cfg.Addr, "dirección de escucha (host:puerto)")
	_ = fs.Parse(args)
	cfg.Addr = *addr

	st := abrirStore(cfg)
	reg := providers.NewRegistry(cfg)
	srv := api.New(cfg, st, reg)
	fmt.Printf("hokasta-service escuchando en %s (auth requerida=%v)\n", cfg.Addr, cfg.RequireAPIKey)
	server := &http.Server{
		Addr:         cfg.Addr,
		Handler:      srv.Handler(),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 120 * time.Second,
	}
	return server.ListenAndServe()
}

func runKeys(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("uso: hokasta keys <create|list|revoke>")
	}
	cfg := config.Load()
	st := abrirStore(cfg)
	ctx := context.Background()
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("keys create", flag.ExitOnError)
		tenant := fs.String("tenant", "", "ID del tenant/ERP cliente")
		nombre := fs.String("nombre", "default", "Nombre descriptivo de la key")
		scope := fs.String("scope", "", "Scope(s) separados por coma (repetible no; usa comas)")
		dias := fs.Int("dias", 365, "Días de vigencia; 0 = sin expiración")
		_ = fs.Parse(args[1:])
		if *tenant == "" {
			return fmt.Errorf("--tenant es requerido")
		}
		scopes := []string{"ruc:read"}
		if *scope != "" {
			scopes = nil
			for _, s := range strings.Split(*scope, ",") {
				if s = strings.TrimSpace(s); s != "" {
					scopes = append(scopes, s)
				}
			}
		}
		key, secret, err := security.Crear(ctx, st, *tenant, *nombre, scopes, *dias)
		if err != nil {
			return err
		}
		fmt.Println("API key creada (guárdala ahora, no se vuelve a mostrar):")
		fmt.Printf("  API_KEY   : %s\n", secret)
		fmt.Printf("  PREFIX    : %s\n", key.KeyPrefix)
		fmt.Printf("  ID        : %s\n", key.ID)
		fmt.Printf("  TENANT    : %s\n", key.TenantID)
		fmt.Printf("  NOMBRE    : %s\n", key.Nombre)
		fmt.Printf("  SCOPES    : %s\n", strings.Join(scopes, ", "))
		exp := "-"
		if key.ExpiraAt.Valid {
			exp = key.ExpiraAt.String
		}
		fmt.Printf("  EXPIRA    : %s\n", exp)
		return nil
	case "list":
		fs := flag.NewFlagSet("keys list", flag.ExitOnError)
		tenant := fs.String("tenant", "", "Filtrar por tenant")
		_ = fs.Parse(args[1:])
		keys, err := st.ListApiKeys(ctx, *tenant)
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			fmt.Println("Sin API keys.")
			return nil
		}
		for _, k := range keys {
			estado := "ACTIVA"
			if k.RevocadoAt.Valid || k.Activo == 0 {
				estado = "REVOCADA"
			}
			exp := "-"
			if k.ExpiraAt.Valid {
				exp = k.ExpiraAt.String
			}
			uso := "-"
			if k.UltimoUsoAt.Valid {
				uso = k.UltimoUsoAt.String
			}
			fmt.Printf("%s  tenant=%s  nombre=%q  scopes=%s  estado=%s  expira=%s  ultimo_uso=%s  id=%s\n",
				k.KeyPrefix, k.TenantID, k.Nombre, k.Scopes.String, estado, exp, uso, k.ID)
		}
		return nil
	case "revoke":
		fs := flag.NewFlagSet("keys revoke", flag.ExitOnError)
		id := fs.String("id", "", "ID (uuid) de la key")
		prefix := fs.String("prefix", "", "Prefijo visible hk_xxxxxxxx")
		_ = fs.Parse(args[1:])
		var key *store.ApiKey
		var err error
		if *id != "" {
			key, err = st.GetApiKeyByID(ctx, *id)
		} else if *prefix != "" {
			key, err = st.GetApiKeyByPrefix(ctx, *prefix)
		} else {
			return fmt.Errorf("indica --id o --prefix")
		}
		if err != nil {
			return err
		}
		if key == nil {
			return fmt.Errorf("no se encontró la API key indicada")
		}
		if err := st.RevokeApiKey(ctx, key.ID); err != nil {
			return err
		}
		fmt.Printf("Revocada: %s (tenant=%s, nombre=%q)\n", key.KeyPrefix, key.TenantID, key.Nombre)
		return nil
	default:
		return fmt.Errorf("subcomando keys desconocido: %s (usa create|list|revoke)", args[0])
	}
}
