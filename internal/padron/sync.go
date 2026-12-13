// Package padron sincroniza los archivos masivos de SUNAT (padrón reducido RUC,
// padrón de locales anexos y padrones de agentes/buenos contribuyentes) hacia
// Postgres usando COPY a una tabla temporal + swap, para nunca dejar la tabla
// vigente vacía si la carga falla a medias.
package padron

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"

	"hokasta-service/internal/store"
	"hokasta-service/internal/ubigeo"
)

const (
	URLPadronRUC   = "http://www2.sunat.gob.pe/padron_reducido_ruc.zip"
	URLPadronAnexo = "https://www.sunat.gob.pe/descargaPRR/padron_reducido_local_anexo.zip"
)

type archivoAgente struct {
	Regimen string
	URL     string
}

var archivosAgentes = []archivoAgente{
	{"retencion", "http://www.sunat.gob.pe/descarga/AgentRet/AgenRet_TXT.zip"},
	{"percepcion", "http://www.sunat.gob.pe/descarga/AgentRet/AgenPerc_TXT.zip"},
	{"percepcion", "http://www.sunat.gob.pe/descarga/AgentRet/AgenPercVI_TXT.zip"},
	{"buen_contribuyente", "http://www.sunat.gob.pe/descarga/BueCont/BueCont_TXT.zip"},
}

type Opciones struct {
	Solo      string // todo | padron | anexos | agentes
	RUCURL    string
	AnexoURL  string
	RUCFile   string // atajo de testing: ruta local al zip (si viene, gana sobre RUCURL)
	AnexoFile string
}

type Syncer struct {
	st *store.Store
}

func New(st *store.Store) *Syncer { return &Syncer{st: st} }

type spec struct {
	Nombre     string // clave en padron_meta
	Tabla      string
	Temp       string
	Columnas   []string
	Mapa       map[string]string // header normalizado -> columna destino
	Requeridas []string
	SchemaTemp string
	Regimen    string // solo agentes: valor constante de la columna regimen
}

var specPadronRUC = spec{
	Nombre: "padron_ruc",
	Tabla:  "padron_ruc",
	Temp:   "padron_ruc_tmp",
	Columnas: []string{
		"ruc", "razon_social", "estado", "condicion", "ubigeo", "tipo_via", "nombre_via",
		"codigo_zona", "tipo_zona", "numero", "interior", "lote", "departamento_int",
		"manzana", "kilometro", "actualizado_at",
	},
	Mapa: map[string]string{
		"RUC": "ruc", "NOMBRE O RAZON SOCIAL": "razon_social",
		"ESTADO DEL CONTRIBUYENTE": "estado", "CONDICION DE DOMICILIO": "condicion",
		"UBIGEO": "ubigeo", "TIPO DE VIA": "tipo_via", "NOMBRE DE VIA": "nombre_via",
		"CODIGO DE ZONA": "codigo_zona", "TIPO DE ZONA": "tipo_zona", "NUMERO": "numero",
		"INTERIOR": "interior", "LOTE": "lote", "DEPARTAMENTO": "departamento_int",
		"MANZANA": "manzana", "KILOMETRO": "kilometro",
	},
	Requeridas: []string{"ruc", "ubigeo"},
	SchemaTemp: `CREATE TABLE padron_ruc_tmp (
		ruc TEXT PRIMARY KEY, razon_social TEXT, estado TEXT, condicion TEXT, ubigeo TEXT,
		tipo_via TEXT, nombre_via TEXT, codigo_zona TEXT, tipo_zona TEXT, numero TEXT,
		interior TEXT, lote TEXT, departamento_int TEXT, manzana TEXT, kilometro TEXT,
		actualizado_at TEXT)`,
}

var specPadronAnexo = spec{
	Nombre: "padron_anexo",
	Tabla:  "padron_anexo",
	Temp:   "padron_anexo_tmp",
	Columnas: []string{
		"ruc", "ubigeo", "tipo_via", "nombre_via", "codigo_zona", "tipo_zona",
		"numero", "kilometro", "interior", "lote", "departamento_int", "manzana",
		"actualizado_at",
	},
	Mapa: map[string]string{
		"RUC": "ruc", "UBIGEO": "ubigeo", "TIPO DE VIA": "tipo_via", "NOMBRE DE VIA": "nombre_via",
		"CODIGO DE ZONA": "codigo_zona", "TIPO DE ZONA": "tipo_zona", "NUMERO": "numero",
		"KILOMETRO": "kilometro", "INTERIOR": "interior", "LOTE": "lote",
		"DEPARTAMENTO": "departamento_int", "MANZANA": "manzana",
	},
	Requeridas: []string{"ruc", "ubigeo"},
	SchemaTemp: `CREATE TABLE padron_anexo_tmp (
		ruc TEXT, ubigeo TEXT, tipo_via TEXT, nombre_via TEXT, codigo_zona TEXT,
		tipo_zona TEXT, numero TEXT, kilometro TEXT, interior TEXT, lote TEXT,
		departamento_int TEXT, manzana TEXT, actualizado_at TEXT)`,
}

var specRegimen = spec{
	Nombre:   "agentes",
	Tabla:    "padron_regimen",
	Temp:     "padron_regimen_tmp",
	Columnas: []string{"ruc", "regimen", "desde", "resolucion"},
	Mapa: map[string]string{
		"RUC": "ruc", "A PARTIR DEL": "desde", "RESOLUCION": "resolucion",
	},
	Requeridas: []string{"ruc", "desde"},
	SchemaTemp: `CREATE TABLE padron_regimen_tmp (
		ruc TEXT, regimen TEXT, desde TEXT, resolucion TEXT)`,
}

func (s *Syncer) Sync(ctx context.Context, opts Opciones) error {
	solo := strings.ToLower(strings.TrimSpace(opts.Solo))
	if solo == "" {
		solo = "todo"
	}
	actualizado := time.Now().UTC().Format(time.RFC3339)

	if solo == "todo" || solo == "padron" {
		url := opts.RUCURL
		if url == "" {
			url = URLPadronRUC
		}
		fuente := opts.RUCFile
		if fuente == "" {
			fuente = url
		}
		fmt.Printf("[padron] sincronizando padrón RUC desde %s\n", fuente)
		if err := s.syncSwap(ctx, specPadronRUC, fuente, actualizado); err != nil {
			return fmt.Errorf("padron_ruc: %w", err)
		}
		fmt.Printf("[padron] padrón RUC OK (%s)\n", actualizado)
	}
	if solo == "todo" || solo == "anexos" {
		url := opts.AnexoURL
		if url == "" {
			url = URLPadronAnexo
		}
		fuente := opts.AnexoFile
		if fuente == "" {
			fuente = url
		}
		fmt.Printf("[padron] sincronizando locales anexos desde %s\n", fuente)
		if err := s.syncSwap(ctx, specPadronAnexo, fuente, actualizado); err != nil {
			return fmt.Errorf("padron_anexo: %w", err)
		}
		fmt.Printf("[padron] locales anexos OK (%s)\n", actualizado)
	}
	if solo == "todo" || solo == "agentes" {
		fmt.Println("[padron] sincronizando agentes de retención/percepción y buenos contribuyentes")
		if err := s.syncAgentes(ctx, actualizado); err != nil {
			return fmt.Errorf("agentes: %w", err)
		}
		fmt.Printf("[padron] padrones de agentes OK (%s)\n", actualizado)
	}
	if solo != "todo" && solo != "padron" && solo != "anexos" && solo != "agentes" {
		return fmt.Errorf("valor de --solo no reconocido: %q (todo|padron|anexos|agentes)", opts.Solo)
	}
	return nil
}

// abrirFuente devuelve la ruta local del zip (descarga si es http) y si debe borrarse.
func abrirFuente(ctx context.Context, fuente string) (string, bool, error) {
	if strings.HasPrefix(fuente, "file://") {
		return strings.TrimPrefix(fuente, "file://"), false, nil
	}
	if !strings.HasPrefix(fuente, "http://") && !strings.HasPrefix(fuente, "https://") {
		if _, err := os.Stat(fuente); err == nil {
			return fuente, false, nil
		}
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fuente, nil)
	req.Header.Set("User-Agent", "hokasta-service/0.1 padron-sync")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", false, fmt.Errorf("descarga %s HTTP %d", fuente, resp.StatusCode)
	}
	tmp, err := os.CreateTemp("", "hokasta-padron-*.zip")
	if err != nil {
		return "", false, err
	}
	pw := &progressWriter{total: resp.ContentLength, cada: 100 << 20}
	if _, err := io.Copy(tmp, io.TeeReader(resp.Body, pw)); err != nil {
		tmp.Close()
		return "", false, err
	}
	if err := tmp.Close(); err != nil {
		return "", false, err
	}
	return tmp.Name(), true, nil
}

type progressWriter struct {
	total  int64
	cada   int64
	equals int64
}

func (w *progressWriter) Write(p []byte) (int, error) {
	w.equals += int64(len(p))
	if w.cada > 0 && w.equals%w.cada < int64(len(p)) {
		if w.total > 0 {
			fmt.Printf("[padron] descargando… %d/%d MB\n", w.equals>>20, w.total>>20)
		} else {
			fmt.Printf("[padron] descargando… %d MB\n", w.equals>>20)
		}
	}
	return len(p), nil
}

func abrirTxtEnZip(rutaZip string) (io.ReadCloser, error) {
	zr, err := zip.OpenReader(rutaZip)
	if err != nil {
		return nil, err
	}
	var elegido *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if !strings.EqualFold(filepath.Ext(f.Name), ".txt") {
			continue
		}
		if elegido == nil || f.UncompressedSize64 > elegido.UncompressedSize64 {
			elegido = f
		}
	}
	if elegido == nil {
		zr.Close()
		return nil, fmt.Errorf("el zip no contiene .txt (%s)", rutaZip)
	}
	rc, err := elegido.Open()
	if err != nil {
		zr.Close()
		return nil, err
	}
	// El padrón viene en ISO-8859-1: se decodifica a UTF-8 en streaming.
	return &zipEntryReadCloser{Reader: transform.NewReader(rc, charmap.Windows1252.NewDecoder()),
		closers: []io.Closer{rc, zr}}, nil
}

type zipEntryReadCloser struct {
	io.Reader
	closers []io.Closer
}

func (z *zipEntryReadCloser) Close() error {
	for _, c := range z.closers {
		_ = c.Close()
	}
	return nil
}

func mapearCabecera(linea string, sp spec) (map[string]int, error) {
	headers := strings.Split(strings.TrimRight(linea, "\r\n"), "|")
	idx := map[string]int{}
	for i, h := range headers {
		norm := ubigeo.Normalizar(strings.TrimSpace(h))
		if col, ok := sp.Mapa[norm]; ok {
			idx[col] = i
		}
	}
	for _, req := range sp.Requeridas {
		if _, ok := idx[req]; !ok {
			return nil, fmt.Errorf("cabecera sin columna requerida %q (recibido: %s)",
				req, strings.Join(headers, ","))
		}
	}
	return idx, nil
}

func valoresLinea(linea string, idx map[string]int, columnas []string,
	regimen, fechaCarga string) []any {
	campos := strings.Split(strings.TrimRight(linea, "\r\n"), "|")
	vals := make([]any, len(columnas))
	for i, col := range columnas {
		switch col {
		case "actualizado_at":
			vals[i] = fechaCarga
		case "regimen":
			vals[i] = regimen
		default:
			v := ""
			if pos, ok := idx[col]; ok && pos < len(campos) {
				v = strings.TrimSpace(campos[pos])
			}
			if col == "desde" {
				if f := convertirFecha(v); f != "" {
					v = f
				}
			}
			vals[i] = v
		}
	}
	return vals
}

func convertirFecha(s string) string {
	t, err := time.Parse("02/01/2006", strings.TrimSpace(s))
	if err != nil {
		return ""
	}
	return t.Format("2006-01-02")
}

// splitLineasPadron corta líneas terminadas en \r, \n o \r\n. Los TXT de SUNAT
// usan solo \r (sin \n), por lo que bufio.ScanLines/ReadString('\n') no sirven.
func splitLineasPadron(data []byte, atEOF bool) (advance int, token []byte, err error) {
	for i := 0; i < len(data); i++ {
		if data[i] == '\n' {
			return i + 1, bytes.TrimSuffix(data[:i], []byte("\r")), nil
		}
		if data[i] == '\r' {
			if i+1 < len(data) {
				if data[i+1] == '\n' {
					return i + 2, data[:i], nil
				}
				return i + 1, data[:i], nil
			}
			if atEOF {
				return i + 1, data[:i], nil
			}
			return 0, nil, nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func nuevoScanner(r io.Reader) *bufio.Scanner {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 0, 64<<10), 16<<20)
	scan.Split(splitLineasPadron)
	return scan
}

type lectorFilas struct {
	scan       *bufio.Scanner
	idx        map[string]int
	columnas   []string
	regimen    string
	fechaCarga string
	cur        []any
	total      int64
	err        error
}

func nuevoLectorFilas(scan *bufio.Scanner, idx map[string]int, columnas []string,
	regimen, fechaCarga string) *lectorFilas {
	return &lectorFilas{scan: scan, idx: idx, columnas: columnas,
		regimen: regimen, fechaCarga: fechaCarga}
}

func (l *lectorFilas) Next() bool {
	for l.scan.Scan() {
		linea := l.scan.Text()
		if strings.TrimSpace(linea) == "" {
			continue
		}
		l.total++
		if l.total%500000 == 0 {
			fmt.Printf("[padron] procesando… %d filas\n", l.total)
		}
		l.cur = valoresLinea(linea, l.idx, l.columnas, l.regimen, l.fechaCarga)
		return true
	}
	l.err = l.scan.Err()
	return false
}

func (l *lectorFilas) Values() ([]any, error) { return l.cur, nil }
func (l *lectorFilas) Err() error             { return l.err }

// prepararStaging deja la tabla temporal creada y vacía.
func (s *Syncer) prepararStaging(ctx context.Context, sp spec) error {
	pool := s.st.Pool()
	if _, err := pool.Exec(ctx, fmt.Sprintf("DROP TABLE IF EXISTS %s", sp.Temp)); err != nil {
		return err
	}
	_, err := pool.Exec(ctx, sp.SchemaTemp)
	return err
}

func (s *Syncer) copiarZip(ctx context.Context, sp spec, rutaZip, regimen, fechaCarga string) (int64, error) {
	rc, err := abrirTxtEnZip(rutaZip)
	if err != nil {
		return 0, err
	}
	defer rc.Close()
	scan := nuevoScanner(rc)
	if !scan.Scan() {
		return 0, fmt.Errorf("leyendo cabecera: %v", scan.Err())
	}
	header := scan.Text()
	idx, err := mapearCabecera(header, sp)
	if err != nil {
		return 0, err
	}
	conn, err := s.st.Pool().Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()
	src := nuevoLectorFilas(scan, idx, sp.Columnas, regimen, fechaCarga)
	n, err := conn.CopyFrom(ctx, pgx.Identifier{sp.Temp}, sp.Columnas, src)
	if err != nil {
		return 0, err
	}
	if src.Err() != nil {
		return n, src.Err()
	}
	return n, nil
}

func (s *Syncer) syncSwap(ctx context.Context, sp spec, fuente, fechaCarga string) error {
	ruta, temporal, err := abrirFuente(ctx, fuente)
	if err != nil {
		return err
	}
	if temporal {
		defer os.Remove(ruta)
	}
	if err := s.prepararStaging(ctx, sp); err != nil {
		return err
	}
	n, err := s.copiarZip(ctx, sp, ruta, "", fechaCarga)
	if err != nil {
		return fmt.Errorf("copia a %s: %w", sp.Temp, err)
	}
	fmt.Printf("[padron] %s: %d filas cargadas en staging\n", sp.Nombre, n)

	pool := s.st.Pool()
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	vieja := sp.Tabla + "_old"
	stmts := []string{
		fmt.Sprintf("DROP TABLE IF EXISTS %s", vieja),
		fmt.Sprintf("ALTER TABLE %s RENAME TO %s", sp.Tabla, vieja),
		fmt.Sprintf("ALTER TABLE %s RENAME TO %s", sp.Temp, sp.Tabla),
		fmt.Sprintf("DROP TABLE %s", vieja),
	}
	if sp.Tabla == "padron_anexo" {
		stmts = append(stmts, `CREATE INDEX IF NOT EXISTS idx_padron_anexo_ruc ON padron_anexo(ruc)`)
	}
	for _, q := range stmts {
		if _, err := tx.Exec(ctx, q); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO padron_meta(clave, valor, actualizado_at)
		VALUES ($1, $2, $3) ON CONFLICT(clave) DO UPDATE SET valor = excluded.valor,
		actualizado_at = excluded.actualizado_at`, sp.Nombre, fechaCarga, fechaCarga); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Syncer) syncAgentes(ctx context.Context, fechaCarga string) error {
	if err := s.prepararStaging(ctx, specRegimen); err != nil {
		return err
	}
	var total int64
	for _, a := range archivosAgentes {
		ruta, temporal, err := abrirFuente(ctx, a.URL)
		if err != nil {
			return fmt.Errorf("%s (%s): %w", a.Regimen, a.URL, err)
		}
		n, cerr := s.copiarZip(ctx, specRegimen, ruta, a.Regimen, fechaCarga)
		if temporal {
			os.Remove(ruta)
		}
		if cerr != nil {
			return fmt.Errorf("%s: %w", a.Regimen, cerr)
		}
		fmt.Printf("[padron] régimen %s: %d filas\n", a.Regimen, n)
		total += n
	}
	pool := s.st.Pool()
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, q := range []string{
		`DELETE FROM padron_regimen`,
		`INSERT INTO padron_regimen(ruc, regimen, desde, resolucion)
			SELECT ruc, regimen, desde, resolucion FROM padron_regimen_tmp
			ON CONFLICT(ruc, regimen) DO NOTHING`,
		`DROP TABLE padron_regimen_tmp`,
	} {
		if _, err := tx.Exec(ctx, q); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO padron_meta(clave, valor, actualizado_at)
		VALUES ($1, $2, $3) ON CONFLICT(clave) DO UPDATE SET valor = excluded.valor,
		actualizado_at = excluded.actualizado_at`, specRegimen.Nombre, fechaCarga, fechaCarga); err != nil {
		return err
	}
	fmt.Printf("[padron] agentes: %d filas en staging\n", total)
	return tx.Commit(ctx)
}
