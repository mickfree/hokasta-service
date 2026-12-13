package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"

	"hokasta-service/internal/ubigeo"
)

// convPgx convierte placeholders estilo ? a $1..$n que espera Postgres vía pgx.
func convPgx(q string) string {
	var b strings.Builder
	n := 0
	for _, r := range q {
		if r == '?' {
			n++
			b.WriteString("$" + strconv.Itoa(n))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *Store) exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return s.DB.ExecContext(ctx, convPgx(q), args...)
}

func (s *Store) query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return s.DB.QueryContext(ctx, convPgx(q), args...)
}

func (s *Store) queryRow(ctx context.Context, q string, args ...any) *sql.Row {
	return s.DB.QueryRowContext(ctx, convPgx(q), args...)
}

func txExec(ctx context.Context, tx *sql.Tx, q string, args ...any) (sql.Result, error) {
	return tx.ExecContext(ctx, convPgx(q), args...)
}

type Store struct {
	DB   *sql.DB
	pool *pgxpool.Pool
}

func (s *Store) Pool() *pgxpool.Pool { return s.pool }

type Contribuyente struct {
	RUC                         string
	RazonSocial                 sql.NullString
	NombreComercial             sql.NullString
	TipoContribuyente           sql.NullString
	TipoDocumento               sql.NullString
	Estado                      sql.NullString
	Condicion                   sql.NullString
	DomicilioFiscal             sql.NullString
	UbigeoCodigo                sql.NullString
	FechaInscripcion            sql.NullString
	FechaInicioActividades      sql.NullString
	SistemaEmisionComprobante   sql.NullString
	ActividadComercioExterior   sql.NullString
	SistemaContabilidad         sql.NullString
	EmisorElectronicoDesde      sql.NullString
	AfiliadoPLEDesde            sql.NullString
	ComprobantesPagoAutorizados sql.NullString
	SistemaEmisionElectronica   sql.NullString
	ComprobantesElectronicos    sql.NullString
	Padrones                    sql.NullString
	RawJSON                     sql.NullString
	ProveedorOrigen             sql.NullString
	ConsultadoAt                sql.NullString
	// Campos derivados (R4): dirección corta, ubigeo INEI y semáforo de padrones.
	Direccion           sql.NullString
	Departamento        sql.NullString
	Provincia           sql.NullString
	Distrito            sql.NullString
	UbigeoFuente        sql.NullString
	EsAgenteRetencion   sql.NullInt64
	EsAgentePercepcion  sql.NullInt64
	EsBuenContribuyente sql.NullInt64
}

type Actividad struct {
	Tipo        string
	Codigo      string
	Descripcion string
	Orden       int
}

type TipoCambioRow struct {
	Fecha        string
	Moneda       string
	Compra       float64
	Venta        float64
	Proveedor    string
	ConsultadoAt string
}

type ApiKey struct {
	ID          string
	TenantID    string
	Nombre      string
	KeyPrefix   string
	KeyHash     string
	Scopes      sql.NullString
	Activo      int
	ExpiraAt    sql.NullString
	UltimoUsoAt sql.NullString
	RevocadoAt  sql.NullString
	CreadoAt    sql.NullString
}

func NuevoID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func Open(databaseURL string) (*Store, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, fmt.Errorf("DATABASE_URL no está configurada (ej. postgres://usuario:pass@host:5432/hokasta_db)")
	}
	databaseURL = strings.Replace(databaseURL, "postgresql://", "postgres://", 1)
	databaseURL = strings.Replace(databaseURL, "postgresql+psycopg://", "postgres://", 1)
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return nil, err
	}
	pool, poolErr := pgxpool.New(context.Background(), databaseURL)
	if poolErr != nil {
		return nil, fmt.Errorf("pool pgx: %w", poolErr)
	}
	db.SetMaxOpenConns(10)
	// Reintenta mientras la BD termina de arrancar (típico en docker compose).
	var pingErr error
	for intento := 0; intento < 30; intento++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		pingErr = db.PingContext(ctx)
		cancel()
		if pingErr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if pingErr != nil {
		return nil, fmt.Errorf("sin conexión a BD tras reintentos: %w", pingErr)
	}
	st := &Store{DB: db, pool: pool}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := st.Migrate(ctx); err != nil {
		return nil, err
	}
	return st, nil
}

var migraciones = []string{
	`CREATE TABLE IF NOT EXISTS contribuyentes (
		ruc TEXT PRIMARY KEY, razon_social TEXT, nombre_comercial TEXT,
		tipo_contribuyente TEXT, tipo_documento TEXT, estado TEXT, condicion TEXT,
		domicilio_fiscal TEXT, ubigeo_codigo TEXT, fecha_inscripcion TEXT,
		fecha_inicio_actividades TEXT, sistema_emision_comprobante TEXT,
		actividad_comercio_exterior TEXT, sistema_contabilidad TEXT,
		emisor_electronico_desde TEXT, afiliado_ple_desde TEXT,
		comprobantes_pago_autorizados TEXT, sistema_emision_electronica TEXT,
		comprobantes_electronicos TEXT, padrones TEXT, raw_json TEXT,
		proveedor_origen TEXT, consultado_at TEXT, actualizado_at TEXT)`,
	`CREATE TABLE IF NOT EXISTS contribuyente_actividades (
		id TEXT PRIMARY KEY, ruc TEXT NOT NULL, tipo TEXT, codigo TEXT, descripcion TEXT,
		orden INTEGER DEFAULT 0, UNIQUE(ruc, tipo, codigo))`,
	`CREATE TABLE IF NOT EXISTS representantes_legales (
		id TEXT PRIMARY KEY, ruc TEXT NOT NULL, tipo_documento TEXT, nro_documento TEXT,
		nombre TEXT, cargo TEXT, fecha_desde TEXT, consultado_at TEXT)`,
	`CREATE TABLE IF NOT EXISTS establecimientos_anexos (
		id TEXT PRIMARY KEY, ruc TEXT NOT NULL, codigo TEXT, tipo TEXT, direccion TEXT,
		actividad_economica TEXT, consultado_at TEXT)`,
	`CREATE TABLE IF NOT EXISTS trabajadores_periodos (
		id TEXT PRIMARY KEY, ruc TEXT NOT NULL, periodo TEXT,
		n_trabajadores INTEGER, n_pensionistas INTEGER, n_prestadores INTEGER,
		UNIQUE(ruc, periodo))`,
	`CREATE TABLE IF NOT EXISTS tipos_cambio_sunat (
		id TEXT PRIMARY KEY, fecha_publicacion TEXT NOT NULL, moneda TEXT DEFAULT 'USD',
		compra NUMERIC(10,3), venta NUMERIC(10,3), proveedor TEXT, consultado_at TEXT,
		UNIQUE(fecha_publicacion, moneda))`,
	`CREATE TABLE IF NOT EXISTS tipos_cambio_sbs (
		id TEXT PRIMARY KEY, fecha_cierre TEXT NOT NULL, moneda TEXT DEFAULT 'USD',
		compra NUMERIC(10,3), venta NUMERIC(10,3), proveedor TEXT, consultado_at TEXT,
		UNIQUE(fecha_cierre, moneda))`,
	`CREATE TABLE IF NOT EXISTS api_keys (
		id TEXT PRIMARY KEY, tenant_id TEXT, nombre TEXT, key_prefix TEXT,
		key_hash TEXT UNIQUE, scopes TEXT, activo INTEGER DEFAULT 1,
		expira_at TEXT, ultimo_uso_at TEXT, revocado_at TEXT, creado_at TEXT)`,
	`CREATE TABLE IF NOT EXISTS consultas_log (
		id TEXT PRIMARY KEY, tenant_id TEXT, dominio TEXT, clave TEXT, proveedor TEXT,
		operacion TEXT, origen TEXT, resultado TEXT, duracion_ms INTEGER, detalle TEXT,
		creado_at TEXT)`,
	`CREATE INDEX IF NOT EXISTS idx_api_keys_hash ON api_keys(key_hash)`,
	`CREATE INDEX IF NOT EXISTS idx_log_tenant ON consultas_log(tenant_id)`,
	// --- R1/R2/R3/R4: ubigeo, padrones masivos y campos derivados ---
	`CREATE TABLE IF NOT EXISTS ubigeo (
		codigo CHAR(6) PRIMARY KEY, departamento TEXT, provincia TEXT, distrito TEXT)`,
	`CREATE TABLE IF NOT EXISTS padron_ruc (
		ruc TEXT PRIMARY KEY, razon_social TEXT, estado TEXT, condicion TEXT, ubigeo TEXT,
		tipo_via TEXT, nombre_via TEXT, codigo_zona TEXT, tipo_zona TEXT, numero TEXT,
		interior TEXT, lote TEXT, departamento_int TEXT, manzana TEXT, kilometro TEXT,
		actualizado_at TEXT)`,
	`CREATE TABLE IF NOT EXISTS padron_anexo (
		ruc TEXT, ubigeo TEXT, tipo_via TEXT, nombre_via TEXT, codigo_zona TEXT,
		tipo_zona TEXT, numero TEXT, kilometro TEXT, interior TEXT, lote TEXT,
		departamento_int TEXT, manzana TEXT, actualizado_at TEXT)`,
	`CREATE INDEX IF NOT EXISTS idx_padron_anexo_ruc ON padron_anexo(ruc)`,
	`CREATE TABLE IF NOT EXISTS padron_regimen (
		ruc TEXT NOT NULL, regimen TEXT NOT NULL, desde TEXT, resolucion TEXT,
		PRIMARY KEY (ruc, regimen))`,
	`CREATE TABLE IF NOT EXISTS padron_meta (
		clave TEXT PRIMARY KEY, valor TEXT, actualizado_at TEXT)`,
	`CREATE TABLE IF NOT EXISTS dni_cache (
		dni TEXT PRIMARY KEY, nombre_completo TEXT, nombres TEXT,
		apellido_paterno TEXT, apellido_materno TEXT, proveedor TEXT, consultado_at TEXT)`,
	`ALTER TABLE contribuyentes ADD COLUMN IF NOT EXISTS direccion TEXT`,
	`ALTER TABLE contribuyentes ADD COLUMN IF NOT EXISTS departamento TEXT`,
	`ALTER TABLE contribuyentes ADD COLUMN IF NOT EXISTS provincia TEXT`,
	`ALTER TABLE contribuyentes ADD COLUMN IF NOT EXISTS distrito TEXT`,
	`ALTER TABLE contribuyentes ADD COLUMN IF NOT EXISTS ubigeo_fuente TEXT`,
	`ALTER TABLE contribuyentes ADD COLUMN IF NOT EXISTS es_agente_retencion INTEGER`,
	`ALTER TABLE contribuyentes ADD COLUMN IF NOT EXISTS es_agente_percepcion INTEGER`,
	`ALTER TABLE contribuyentes ADD COLUMN IF NOT EXISTS es_buen_contribuyente INTEGER`,
	`ALTER TABLE establecimientos_anexos ADD COLUMN IF NOT EXISTS direccion_corta TEXT`,
	`ALTER TABLE establecimientos_anexos ADD COLUMN IF NOT EXISTS ubigeo TEXT`,
	`ALTER TABLE establecimientos_anexos ADD COLUMN IF NOT EXISTS departamento TEXT`,
	`ALTER TABLE establecimientos_anexos ADD COLUMN IF NOT EXISTS provincia TEXT`,
	`ALTER TABLE establecimientos_anexos ADD COLUMN IF NOT EXISTS distrito TEXT`,
}

func (s *Store) Migrate(ctx context.Context) error {
	for _, q := range migraciones {
		if _, err := s.exec(ctx, q); err != nil {
			return fmt.Errorf("migración: %w (%s)", err, q[:40])
		}
	}
	return s.seedUbigeo(ctx)
}

// seedUbigeo puebla la tabla ubigeo desde el CSV embebido (solo si está vacía).
func (s *Store) seedUbigeo(ctx context.Context) error {
	var n int
	if err := s.queryRow(ctx, `SELECT COUNT(*) FROM ubigeo`).Scan(&n); err != nil {
		return fmt.Errorf("conteo ubigeo: %w", err)
	}
	if n > 0 {
		return nil
	}
	cat, err := ubigeo.Load()
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range cat.Entries() {
		if _, err := txExec(ctx, tx, `INSERT INTO ubigeo(codigo, departamento, provincia, distrito)
			VALUES (?, ?, ?, ?) ON CONFLICT(codigo) DO NOTHING`,
			e.Codigo, e.Departamento, e.Provincia, e.Distrito); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func ns(v *string) sql.NullString {
	if v == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *v, Valid: true}
}

func (s *Store) GetContribuyente(ctx context.Context, ruc string) (*Contribuyente, error) {
	row := s.queryRow(ctx, `SELECT ruc, razon_social, nombre_comercial,
		tipo_contribuyente, tipo_documento, estado, condicion, domicilio_fiscal, ubigeo_codigo,
		fecha_inscripcion, fecha_inicio_actividades, sistema_emision_comprobante,
		actividad_comercio_exterior, sistema_contabilidad, emisor_electronico_desde,
		afiliado_ple_desde, comprobantes_pago_autorizados, sistema_emision_electronica,
		comprobantes_electronicos, padrones, raw_json, proveedor_origen, consultado_at,
		direccion, departamento, provincia, distrito, ubigeo_fuente,
		es_agente_retencion, es_agente_percepcion, es_buen_contribuyente
		FROM contribuyentes WHERE ruc = ?`, ruc)
	c := &Contribuyente{}
	err := row.Scan(&c.RUC, &c.RazonSocial, &c.NombreComercial, &c.TipoContribuyente,
		&c.TipoDocumento, &c.Estado, &c.Condicion, &c.DomicilioFiscal, &c.UbigeoCodigo,
		&c.FechaInscripcion, &c.FechaInicioActividades, &c.SistemaEmisionComprobante,
		&c.ActividadComercioExterior, &c.SistemaContabilidad, &c.EmisorElectronicoDesde,
		&c.AfiliadoPLEDesde, &c.ComprobantesPagoAutorizados, &c.SistemaEmisionElectronica,
		&c.ComprobantesElectronicos, &c.Padrones, &c.RawJSON, &c.ProveedorOrigen, &c.ConsultadoAt,
		&c.Direccion, &c.Departamento, &c.Provincia, &c.Distrito, &c.UbigeoFuente,
		&c.EsAgenteRetencion, &c.EsAgentePercepcion, &c.EsBuenContribuyente)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) GetActividades(ctx context.Context, ruc string) ([]Actividad, error) {
	rows, err := s.query(ctx,
		`SELECT tipo, codigo, descripcion, orden FROM contribuyente_actividades
		 WHERE ruc = ? ORDER BY orden ASC`, ruc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Actividad
	for rows.Next() {
		var a Actividad
		var tipo, cod, desc sql.NullString
		if err := rows.Scan(&tipo, &cod, &desc, &a.Orden); err != nil {
			return nil, err
		}
		a.Tipo, a.Codigo, a.Descripcion = tipo.String, cod.String, desc.String
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) UpsertContribuyente(ctx context.Context, c *Contribuyente, acts []Actividad) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := txExec(ctx, tx, `INSERT INTO contribuyentes (
		ruc, razon_social, nombre_comercial, tipo_contribuyente, tipo_documento, estado,
		condicion, domicilio_fiscal, ubigeo_codigo, fecha_inscripcion, fecha_inicio_actividades,
		sistema_emision_comprobante, actividad_comercio_exterior, sistema_contabilidad,
		emisor_electronico_desde, afiliado_ple_desde, comprobantes_pago_autorizados,
		sistema_emision_electronica, comprobantes_electronicos, padrones, raw_json,
		proveedor_origen, consultado_at, actualizado_at,
		direccion, departamento, provincia, distrito, ubigeo_fuente,
		es_agente_retencion, es_agente_percepcion, es_buen_contribuyente)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(ruc) DO UPDATE SET razon_social=excluded.razon_social,
		nombre_comercial=excluded.nombre_comercial, tipo_contribuyente=excluded.tipo_contribuyente,
		tipo_documento=excluded.tipo_documento, estado=excluded.estado, condicion=excluded.condicion,
		domicilio_fiscal=excluded.domicilio_fiscal, ubigeo_codigo=excluded.ubigeo_codigo,
		fecha_inscripcion=excluded.fecha_inscripcion, fecha_inicio_actividades=excluded.fecha_inicio_actividades,
		sistema_emision_comprobante=excluded.sistema_emision_comprobante,
		actividad_comercio_exterior=excluded.actividad_comercio_exterior,
		sistema_contabilidad=excluded.sistema_contabilidad,
		emisor_electronico_desde=excluded.emisor_electronico_desde,
		afiliado_ple_desde=excluded.afiliado_ple_desde,
		comprobantes_pago_autorizados=excluded.comprobantes_pago_autorizados,
		sistema_emision_electronica=excluded.sistema_emision_electronica,
		comprobantes_electronicos=excluded.comprobantes_electronicos, padrones=excluded.padrones,
		raw_json=excluded.raw_json, proveedor_origen=excluded.proveedor_origen,
		consultado_at=excluded.consultado_at, actualizado_at=excluded.actualizado_at,
		direccion=excluded.direccion, departamento=excluded.departamento,
		provincia=excluded.provincia, distrito=excluded.distrito,
		ubigeo_fuente=excluded.ubigeo_fuente,
		es_agente_retencion=excluded.es_agente_retencion,
		es_agente_percepcion=excluded.es_agente_percepcion,
		es_buen_contribuyente=excluded.es_buen_contribuyente`,
		c.RUC, c.RazonSocial, c.NombreComercial, c.TipoContribuyente, c.TipoDocumento,
		c.Estado, c.Condicion, c.DomicilioFiscal, c.UbigeoCodigo, c.FechaInscripcion,
		c.FechaInicioActividades, c.SistemaEmisionComprobante, c.ActividadComercioExterior,
		c.SistemaContabilidad, c.EmisorElectronicoDesde, c.AfiliadoPLEDesde,
		c.ComprobantesPagoAutorizados, c.SistemaEmisionElectronica, c.ComprobantesElectronicos,
		c.Padrones, c.RawJSON, c.ProveedorOrigen, now, now,
		c.Direccion, c.Departamento, c.Provincia, c.Distrito, c.UbigeoFuente,
		c.EsAgenteRetencion, c.EsAgentePercepcion, c.EsBuenContribuyente); err != nil {
		return err
	}
	if _, err := txExec(ctx, tx, `DELETE FROM contribuyente_actividades WHERE ruc = ?`, c.RUC); err != nil {
		return err
	}
	for _, a := range acts {
		if _, err := txExec(ctx, tx,
			`INSERT INTO contribuyente_actividades(id, ruc, tipo, codigo, descripcion, orden)
			 VALUES (?,?,?,?,?,?)`, NuevoID(), c.RUC, a.Tipo, a.Codigo, a.Descripcion, a.Orden); err != nil {
			return err
		}
	}
	c.ConsultadoAt = sql.NullString{String: now, Valid: true}
	return tx.Commit()
}

func (s *Store) ReplaceRepresentantes(ctx context.Context, ruc string, reps []map[string]any) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := txExec(ctx, tx, `DELETE FROM representantes_legales WHERE ruc = ?`, ruc); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, r := range reps {
		if _, err := txExec(ctx, tx, `INSERT INTO representantes_legales
			(id, ruc, tipo_documento, nro_documento, nombre, cargo, fecha_desde, consultado_at)
			VALUES (?,?,?,?,?,?,?,?)`, NuevoID(), ruc, strOrNil(r["tipo_documento"]),
			strOrNil(r["nro_documento"]), strOrNil(r["nombre"]), strOrNil(r["cargo"]),
			ns(parseFechaPtr(r["fecha_desde"])), now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func parseFechaPtr(v any) *string {
	if v == nil {
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return nil
	}
	// ya viene dd/mm/yyyy del proveedor SUNAT; se normaliza a yyyy-mm-dd
	if len(s) == 10 && s[2] == '/' {
		if t, err := time.Parse("02/01/2006", s); err == nil {
			out := t.Format("2006-01-02")
			return &out
		}
	}
	if s == "-" {
		return nil
	}
	return &s
}

func strOrNil(v any) sql.NullString {
	if v == nil {
		return sql.NullString{}
	}
	s, _ := v.(string)
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func (s *Store) ReplaceAnexos(ctx context.Context, ruc string, anexos []map[string]any) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := txExec(ctx, tx, `DELETE FROM establecimientos_anexos WHERE ruc = ?`, ruc); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, a := range anexos {
		if _, err := txExec(ctx, tx, `INSERT INTO establecimientos_anexos
			(id, ruc, codigo, tipo, direccion, actividad_economica, consultado_at,
			 direccion_corta, ubigeo, departamento, provincia, distrito)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, NuevoID(), ruc, strOrNil(a["codigo"]), strOrNil(a["tipo"]),
			strOrNil(a["direccion"]), strOrNil(a["actividad_economica"]), now,
			strOrNil(a["direccion_corta"]), strOrNil(a["ubigeo"]), strOrNil(a["departamento"]),
			strOrNil(a["provincia"]), strOrNil(a["distrito"])); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ReplaceTrabajadores(ctx context.Context, ruc string, periodos []map[string]any) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := txExec(ctx, tx, `DELETE FROM trabajadores_periodos WHERE ruc = ?`, ruc); err != nil {
		return err
	}
	for _, p := range periodos {
		if _, err := txExec(ctx, tx, `INSERT INTO trabajadores_periodos
			(id, ruc, periodo, n_trabajadores, n_pensionistas, n_prestadores)
			VALUES (?,?,?,?,?,?)`, NuevoID(), ruc, strOrNil(p["periodo"]),
			intOrNil(p["n_trabajadores"]), intOrNil(p["n_pensionistas"]),
			intOrNil(p["n_prestadores"])); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func intOrNil(v any) sql.NullInt64 {
	switch x := v.(type) {
	case int:
		return sql.NullInt64{Int64: int64(x), Valid: true}
	case int64:
		return sql.NullInt64{Int64: x, Valid: true}
	case float64:
		return sql.NullInt64{Int64: int64(x), Valid: true}
	}
	return sql.NullInt64{}
}

func (s *Store) UpsertTCSunat(ctx context.Context, filas []TipoCambioRow) error {
	return s.upsertTC(ctx, "tipos_cambio_sunat", "fecha_publicacion", filas)
}

func (s *Store) UpsertTCSbs(ctx context.Context, filas []TipoCambioRow) error {
	return s.upsertTC(ctx, "tipos_cambio_sbs", "fecha_cierre", filas)
}

func (s *Store) upsertTC(ctx context.Context, tabla, colFecha string, filas []TipoCambioRow) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339)
	q := fmt.Sprintf(`INSERT INTO %s(id, %s, moneda, compra, venta, proveedor, consultado_at)
		VALUES (?,?,?,?,?,?,?) ON CONFLICT(%s, moneda) DO UPDATE SET compra=excluded.compra,
		venta=excluded.venta, proveedor=excluded.proveedor, consultado_at=excluded.consultado_at`,
		tabla, colFecha, colFecha)
	for _, f := range filas {
		if _, err := txExec(ctx, tx, q, NuevoID(), f.Fecha, f.Moneda, f.Compra, f.Venta,
			f.Proveedor, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetTCSunat(ctx context.Context, fecha, moneda string) (*TipoCambioRow, error) {
	return s.getTC(ctx, "tipos_cambio_sunat", "fecha_publicacion", fecha, moneda, "exact")
}

func (s *Store) GetTCSunatUltimo(ctx context.Context, hasta, moneda string) (*TipoCambioRow, error) {
	return s.getTC(ctx, "tipos_cambio_sunat", "fecha_publicacion", hasta, moneda, "le")
}

func (s *Store) GetTCSbs(ctx context.Context, fecha, moneda string) (*TipoCambioRow, error) {
	return s.getTC(ctx, "tipos_cambio_sbs", "fecha_cierre", fecha, moneda, "exact")
}

func (s *Store) GetTCSbsUltimo(ctx context.Context, hasta, moneda string) (*TipoCambioRow, error) {
	return s.getTC(ctx, "tipos_cambio_sbs", "fecha_cierre", hasta, moneda, "le")
}

func (s *Store) getTC(ctx context.Context, tabla, colFecha, fecha, moneda, modo string) (*TipoCambioRow, error) {
	var q string
	if modo == "exact" {
		q = fmt.Sprintf(`SELECT %s, moneda, compra, venta, proveedor, consultado_at
			FROM %s WHERE %s = ? AND moneda = ?`, colFecha, tabla, colFecha)
	} else {
		q = fmt.Sprintf(`SELECT %s, moneda, compra, venta, proveedor, consultado_at
			FROM %s WHERE %s <= ? AND moneda = ? ORDER BY %s DESC LIMIT 1`, colFecha, tabla, colFecha, colFecha)
	}
	row := &TipoCambioRow{}
	var compra, venta sql.NullFloat64
	var prov, cons sql.NullString
	err := s.queryRow(ctx, q, fecha, moneda).Scan(
		&row.Fecha, &row.Moneda, &compra, &venta, &prov, &cons)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.Compra, row.Venta, row.Proveedor, row.ConsultadoAt = compra.Float64, venta.Float64, prov.String, cons.String
	return row, nil
}

func scanApiKey(row interface{ Scan(dest ...any) error }) (*ApiKey, error) {
	k := &ApiKey{}
	err := row.Scan(&k.ID, &k.TenantID, &k.Nombre, &k.KeyPrefix, &k.KeyHash, &k.Scopes,
		&k.Activo, &k.ExpiraAt, &k.UltimoUsoAt, &k.RevocadoAt, &k.CreadoAt)
	if err != nil {
		return nil, err
	}
	return k, nil
}

const apiKeyCols = `id, tenant_id, nombre, key_prefix, key_hash, scopes, activo, expira_at, ultimo_uso_at, revocado_at, creado_at`

func (s *Store) CreateApiKey(ctx context.Context, k *ApiKey) error {
	_, err := s.exec(ctx, `INSERT INTO api_keys(`+apiKeyCols+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`, k.ID, k.TenantID, k.Nombre, k.KeyPrefix, k.KeyHash,
		k.Scopes, k.Activo, k.ExpiraAt, k.UltimoUsoAt, k.RevocadoAt, k.CreadoAt)
	return err
}

func (s *Store) GetApiKeyByHash(ctx context.Context, hash string) (*ApiKey, error) {
	k, err := scanApiKey(s.queryRow(ctx,
		`SELECT `+apiKeyCols+` FROM api_keys WHERE key_hash = ?`, hash))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return k, err
}

func (s *Store) GetApiKeyByPrefix(ctx context.Context, prefix string) (*ApiKey, error) {
	k, err := scanApiKey(s.queryRow(ctx,
		`SELECT `+apiKeyCols+` FROM api_keys WHERE key_prefix = ? ORDER BY creado_at DESC LIMIT 1`, prefix))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return k, err
}

func (s *Store) GetApiKeyByID(ctx context.Context, id string) (*ApiKey, error) {
	k, err := scanApiKey(s.queryRow(ctx,
		`SELECT `+apiKeyCols+` FROM api_keys WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return k, err
}

func (s *Store) ListApiKeys(ctx context.Context, tenant string) ([]*ApiKey, error) {
	q := `SELECT ` + apiKeyCols + ` FROM api_keys`
	args := []any{}
	if tenant != "" {
		q += ` WHERE tenant_id = ?`
		args = append(args, tenant)
	}
	q += ` ORDER BY creado_at DESC`
	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*ApiKey
	for rows.Next() {
		k, err := scanApiKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) RevokeApiKey(ctx context.Context, id string) error {
	_, err := s.exec(ctx,
		`UPDATE api_keys SET activo = 0, revocado_at = ? WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339), id)
	return err
}

func (s *Store) TouchApiKey(ctx context.Context, id string) error {
	_, err := s.exec(ctx,
		`UPDATE api_keys SET ultimo_uso_at = ? WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339), id)
	return err
}

func (s *Store) Log(ctx context.Context, tenantID, dominio, clave, proveedor,
	operacion, origen, resultado string, duracionMs int64, detalle string) {
	_, _ = s.exec(ctx, `INSERT INTO consultas_log
		(id, tenant_id, dominio, clave, proveedor, operacion, origen, resultado, duracion_ms, detalle, creado_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`, NuevoID(), tenantID, dominio, clave, proveedor,
		operacion, origen, resultado, duracionMs, detalle,
		time.Now().UTC().Format(time.RFC3339))
}

// ---------- Padrones masivos (R2/R3) y cache DNI (R6) ----------

type PadronRuc struct {
	RUC, RazonSocial, Estado, Condicion, Ubigeo string
	TipoVia, NombreVia, CodigoZona, TipoZona    string
	Numero, Interior, Lote, DepartamentoInt     string
	Manzana, Kilometro, ActualizadoAt           string
}

func (s *Store) GetPadronRuc(ctx context.Context, ruc string) (*PadronRuc, error) {
	row := s.queryRow(ctx, `SELECT ruc, razon_social, estado, condicion, ubigeo,
		tipo_via, nombre_via, codigo_zona, tipo_zona, numero, interior, lote,
		departamento_int, manzana, kilometro, actualizado_at
		FROM padron_ruc WHERE ruc = ?`, ruc)
	var vals [16]sql.NullString
	ptrs := make([]any, 16)
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := row.Scan(ptrs...); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	v := func(i int) string { return vals[i].String }
	return &PadronRuc{
		RUC: v(0), RazonSocial: v(1), Estado: v(2), Condicion: v(3), Ubigeo: v(4),
		TipoVia: v(5), NombreVia: v(6), CodigoZona: v(7), TipoZona: v(8), Numero: v(9),
		Interior: v(10), Lote: v(11), DepartamentoInt: v(12), Manzana: v(13),
		Kilometro: v(14), ActualizadoAt: v(15),
	}, nil
}

type PadronAnexo struct {
	RUC             string
	Ubigeo          string
	TipoVia         string
	NombreVia       string
	CodigoZona      string
	TipoZona        string
	Numero          string
	Kilometro       string
	Interior        string
	Lote            string
	DepartamentoInt string
	Manzana         string
}

func (s *Store) GetPadronAnexos(ctx context.Context, ruc string) ([]PadronAnexo, error) {
	rows, err := s.query(ctx, `SELECT ruc, ubigeo, tipo_via, nombre_via, codigo_zona,
		tipo_zona, numero, kilometro, interior, lote, departamento_int, manzana
		FROM padron_anexo WHERE ruc = ?`, ruc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PadronAnexo
	for rows.Next() {
		var vals [12]sql.NullString
		ptrs := make([]any, 12)
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		v := func(i int) string { return vals[i].String }
		out = append(out, PadronAnexo{
			RUC: v(0), Ubigeo: v(1), TipoVia: v(2), NombreVia: v(3), CodigoZona: v(4),
			TipoZona: v(5), Numero: v(6), Kilometro: v(7), Interior: v(8), Lote: v(9),
			DepartamentoInt: v(10), Manzana: v(11)})
	}
	return out, rows.Err()
}

// GetRegimenes devuelve los regimenes vigentes del RUC según padron_regimen.
func (s *Store) GetRegimenes(ctx context.Context, ruc string) (map[string]bool, error) {
	rows, err := s.query(ctx, `SELECT regimen FROM padron_regimen WHERE ruc = ?`, ruc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var reg string
		if err := rows.Scan(&reg); err != nil {
			return nil, err
		}
		out[reg] = true
	}
	return out, rows.Err()
}

func (s *Store) SetPadronMeta(ctx context.Context, clave, valor string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.exec(ctx, `INSERT INTO padron_meta(clave, valor, actualizado_at)
		VALUES (?, ?, ?) ON CONFLICT(clave) DO UPDATE SET valor = excluded.valor,
		actualizado_at = excluded.actualizado_at`, clave, valor, now)
	return err
}

func (s *Store) GetPadronMeta(ctx context.Context, clave string) (string, bool, error) {
	var valor string
	err := s.queryRow(ctx, `SELECT valor FROM padron_meta WHERE clave = ?`, clave).Scan(&valor)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return valor, err == nil, err
}

type DniCache struct {
	DNI             string
	NombreCompleto  string
	Nombres         string
	ApellidoPaterno string
	ApellidoMaterno string
	Proveedor       string
	ConsultadoAt    string
}

func (s *Store) GetDNICache(ctx context.Context, dni string) (*DniCache, error) {
	row := s.queryRow(ctx, `SELECT dni, nombre_completo, nombres, apellido_paterno,
		apellido_materno, proveedor, consultado_at FROM dni_cache WHERE dni = ?`, dni)
	var vals [7]sql.NullString
	ptrs := make([]any, 7)
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := row.Scan(ptrs...); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	v := func(i int) string { return vals[i].String }
	return &DniCache{DNI: v(0), NombreCompleto: v(1), Nombres: v(2),
		ApellidoPaterno: v(3), ApellidoMaterno: v(4), Proveedor: v(5),
		ConsultadoAt: v(6)}, nil
}

func (s *Store) UpsertDNICache(ctx context.Context, d *DniCache) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.exec(ctx, `INSERT INTO dni_cache(dni, nombre_completo, nombres,
		apellido_paterno, apellido_materno, proveedor, consultado_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(dni) DO UPDATE SET nombre_completo = excluded.nombre_completo,
		nombres = excluded.nombres, apellido_paterno = excluded.apellido_paterno,
		apellido_materno = excluded.apellido_materno, proveedor = excluded.proveedor,
		consultado_at = excluded.consultado_at`,
		d.DNI, d.NombreCompleto, d.Nombres, d.ApellidoPaterno, d.ApellidoMaterno,
		d.Proveedor, now)
	return err
}
