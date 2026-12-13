package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/text/encoding/charmap"
)

var extrasAcciones = []struct{ Accion, Clave string }{
	{"getinfHis", "informacion_historica"},
	{"getInfoDC", "deuda_coactiva"},
	{"getInfoOT", "omisiones_tributarias"},
	{"getCantTrab", "cantidad_trabajadores"},
	{"getActPro", "actas_probatorias"},
	{"getActCPF", "facturas_fisicas"},
	{"getReactivaPeru", "reactiva_peru"},
	{"getPGarantiaCOVID19", "programa_garantia_covid19"},
	{"getRepLeg", "representantes_legales"},
	{"getLocAnex", "establecimientos_anexos"},
}

type SunatProveedor struct {
	Base     string
	TCBase   string
	Timeout  time.Duration
}

func NewSunat(base, tcBase string, timeout time.Duration) *SunatProveedor {
	return &SunatProveedor{Base: base, TCBase: tcBase, Timeout: timeout}
}

func (p *SunatProveedor) Nombre() string                 { return "sunat" }
func (p *SunatProveedor) Capacidades() []string          { return []string{"contribuyente", "documento", "extras", "tc_sunat"} }

func (p *SunatProveedor) cliente() (*http.Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	return &http.Client{Jar: jar, Timeout: p.Timeout}, nil
}

func (p *SunatProveedor) sesion(ctx context.Context, urlInicial string) (*http.Client, error) {
	c, err := p.cliente()
	if err != nil {
		return nil, &ProveedorError{fmt.Sprintf("cookie jar: %v", err), p.Nombre()}
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, urlInicial, nil)
	req.Header.Set("User-Agent", UA)
	resp, err := c.Do(req)
	if err != nil {
		return nil, &ProveedorError{fmt.Sprintf("SUNAT no responde: %v", err), p.Nombre()}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return c, nil
}

const UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131.0 Safari/537.36"

// docDesdeRespuesta decodifica el HTML de SUNAT (ISO-8859-1 crudo) a UTF-8 válido
// antes de parsearlo; sin esto, Postgres rechaza textos como «ANÁLISIS».
func docDesdeRespuesta(resp *http.Response) (*goquery.Document, error) {
	cuerpo, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "iso-8859-1") || strings.Contains(ct, "windows-1252") {
		decodificado, derr := charmap.Windows1252.NewDecoder().Bytes(cuerpo)
		if derr == nil {
			cuerpo = decodificado
		}
	}
	return goquery.NewDocumentFromReader(bytes.NewReader(cuerpo))
}

func (p *SunatProveedor) postRUC(ctx context.Context, c *http.Client, accion string,
	params url.Values, referer string) (*goquery.Document, error) {
	data := url.Values{}
	data.Set("accion", accion)
	data.Set("razSoc", "")
	data.Set("nroRuc", "")
	data.Set("nrodoc", "")
	data.Set("token", TokenFalso())
	data.Set("contexto", "ti-it")
	data.Set("modo", "1")
	for k, vs := range params {
		for _, v := range vs {
			data.Set(k, v)
		}
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.Base+"jcrS00Alias",
		strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", UA)
	req.Header.Set("Referer", p.Base+referer)
	resp, err := c.Do(req)
	if err != nil {
		return nil, &ProveedorError{fmt.Sprintf("POST SUNAT %s falló: %v", accion, err), p.Nombre()}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, &ProveedorError{fmt.Sprintf("POST SUNAT %s HTTP %d", accion, resp.StatusCode), p.Nombre()}
	}
	doc, err := docDesdeRespuesta(resp)
	if err != nil {
		return nil, &ProveedorError{fmt.Sprintf("parse SUNAT %s: %v", accion, err), p.Nombre()}
	}
	return doc, nil
}

func parseFicha(doc *goquery.Document) map[string]any {
	raw := map[string]any{}
	doc.Find(".list-group-item").Each(func(_ int, it *goquery.Selection) {
		if it.HasClass("hidden-print") {
			return
		}
		var vals []any
		it.Find(".row > div").Each(func(_ int, c *goquery.Selection) {
			tbl := c.Find("table.tblResultado")
			if tbl.Length() > 0 {
				var celdas []any
				tbl.Find("td").Each(func(_ int, td *goquery.Selection) {
					celdas = append(celdas, LimpiarEspacios(td.Text()))
				})
				vals = append(vals, celdas)
			} else {
				vals = append(vals, strings.TrimRight(LimpiarEspacios(c.Text()), ":"))
			}
		})
		for i := 0; i+1 < len(vals); i += 2 {
			if lab, ok := vals[i].(string); ok {
				raw[lab] = vals[i+1]
			}
		}
	})
	if foot := doc.Find(".panel-footer"); foot.Length() > 0 {
		raw["_fecha_consulta"] = strings.TrimSpace(strings.Replace(
			LimpiarEspacios(foot.Text()), "Fecha consulta:", "", 1))
	}
	return raw
}

func optStr(raw map[string]any, clave string) any {
	v, ok := raw[clave]
	if !ok || v == nil {
		return nil
	}
	s, _ := v.(string)
	if s == "-" || s == "" {
		return nil
	}
	return s
}

func fechaOpt(raw map[string]any, clave string) any {
	s, _ := raw[clave].(string)
	if f := ParseFechaSUNAT(s); f != "" {
		return f
	}
	return nil
}

func comoLista(v any) []any {
	switch t := v.(type) {
	case nil:
		return []any{}
	case []any:
		return t
	case []string:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = x
		}
		return out
	default:
		return []any{v}
	}
}

var reActividad = regexp.MustCompile(`^\s*(Principal|Secundaria\s*\d+)\s*-\s*(\d{4})\s*-\s*(.+)$`)
var reCE = regexp.MustCompile(`([A-ZÁÉÍÓÚÑ ]+?)\s*\(desde\s*([^)]+)\)`)

func normalizar(raw map[string]any, ruc string) map[string]any {
	primero, _ := raw["Número de RUC"].(string)
	razon := primero
	if i := strings.Index(primero, " - "); i >= 0 {
		razon = strings.TrimSpace(primero[i+3:])
	}
	actsRaw := comoLista(raw["Actividad(es) Económica(s)"])
	acts := []any{}
	for _, item := range actsRaw {
		s, _ := item.(string)
		if m := reActividad.FindStringSubmatch(s); m != nil {
			acts = append(acts, map[string]any{
				"tipo": LimpiarEspacios(m[1]), "codigo": m[2], "descripcion": LimpiarEspacios(m[3])})
		} else if s != "" {
			acts = append(acts, map[string]any{
				"tipo": "Desconocido", "codigo": "", "descripcion": LimpiarEspacios(s)})
		}
	}
	ceRaw, _ := raw["Comprobantes Electrónicos"].(string)
	ce := []any{}
	for _, m := range reCE.FindAllStringSubmatch(strings.ToUpper(ceRaw), -1) {
		ce = append(ce, map[string]any{"tipo": LimpiarEspacios(m[1]), "desde": strings.TrimSpace(m[2])})
	}
	return map[string]any{
		"ruc":                           ruc,
		"razon_social":                  nilIfEmpty(razon),
		"nombre_comercial":              optStr(raw, "Nombre Comercial"),
		"tipo_contribuyente":            optStr(raw, "Tipo Contribuyente"),
		"tipo_documento":                optStr(raw, "Tipo de Documento"),
		"estado":                        optStr(raw, "Estado del Contribuyente"),
		"condicion":                     optStr(raw, "Condición del Contribuyente"),
		"domicilio_fiscal":              optStr(raw, "Domicilio Fiscal"),
		"ubigeo_codigo":                 nil,
		"fecha_inscripcion":             fechaOpt(raw, "Fecha de Inscripción"),
		"fecha_inicio_actividades":      fechaOpt(raw, "Fecha de Inicio de Actividades"),
		"sistema_emision_comprobante":   optStr(raw, "Sistema Emisión de Comprobante"),
		"actividad_comercio_exterior":   optStr(raw, "Actividad Comercio Exterior"),
		"sistema_contabilidad":          optStr(raw, "Sistema Contabilidad"),
		"emisor_electronico_desde":      fechaOpt(raw, "Emisor electrónico desde"),
		"afiliado_ple_desde":            fechaOpt(raw, "Afiliado al PLE desde"),
		"actividades_economicas":        acts,
		"comprobantes_pago_autorizados": comoLista(raw["Comprobantes de Pago c/aut. de impresión (F. 806 u 816)"]),
		"sistema_emision_electronica":   comoLista(raw["Sistema de Emisión Electrónica"]),
		"comprobantes_electronicos":     ce,
		"padrones":                      comoLista(raw["Padrones"]),
	}
}

func nilIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return strings.TrimSpace(s)
}

func (p *SunatProveedor) ObtenerContribuyente(ctx context.Context, ruc string) (*ProviderData, error) {
	c, err := p.sesion(ctx, p.Base+"FrameCriterioBusquedaWeb.jsp")
	if err != nil {
		return nil, err
	}
	par := url.Values{}
	par.Set("nroRuc", ruc)
	par.Set("search1", ruc)
	doc, err := p.postRUC(ctx, c, "consPorRuc", par, "FrameCriterioBusquedaWeb.jsp")
	if err != nil {
		return nil, err
	}
	raw := parseFicha(doc)
	if len(raw) <= 1 {
		texto := "RUC no encontrado"
		if panel := doc.Find(".panel-body"); panel.Length() > 0 {
			texto = LimpiarEspacios(panel.Text())
		}
		return nil, fmt.Errorf("%w: %s", ErrNoEncontrado, texto)
	}
	return &ProviderData{Data: normalizar(raw, ruc), Raw: raw, Proveedor: p.Nombre()}, nil
}

var reVinculados = regexp.MustCompile(`(?i)RUC:\s*(\d{11})\s+(.+?)\s+Ubicaci[oó]n:\s*(.+?)\s+Estado:\s*([A-ZÁÉÍÓÚ]+)`)

func (p *SunatProveedor) BuscarPorDocumento(ctx context.Context, tipo, numero string) (*ProviderData, error) {
	c, err := p.sesion(ctx, p.Base+"FrameCriterioBusquedaWeb.jsp")
	if err != nil {
		return nil, err
	}
	par := url.Values{}
	par.Set("nrodoc", numero)
	par.Set("tipdoc", tipo)
	par.Set("search2", numero)
	par.Set("rbtnTipo", "2")
	doc, err := p.postRUC(ctx, c, "consPorTipdoc", par, "FrameCriterioBusquedaWeb.jsp")
	if err != nil {
		return nil, err
	}
	texto := LimpiarEspacios(doc.Text())
	var encontrados []any
	for _, m := range reVinculados.FindAllStringSubmatch(texto, -1) {
		encontrados = append(encontrados, map[string]any{
			"ruc": m[1], "nombre": LimpiarEspacios(m[2]),
			"ubicacion": LimpiarEspacios(m[3]), "estado": strings.ToUpper(LimpiarEspacios(m[4])),
		})
	}
	if len(encontrados) == 0 {
		return nil, fmt.Errorf("%w: Sin contribuyentes vinculados al documento consultado", ErrNoEncontrado)
	}
	data := map[string]any{"tipo_documento": tipo, "nro_documento": numero,
		"contribuyentes": encontrados}
	return &ProviderData{Data: data, Raw: data, Proveedor: p.Nombre()}, nil
}

func tablasDe(doc *goquery.Document) [][][]string {
	var out [][][]string
	doc.Find("table").Each(func(_ int, tbl *goquery.Selection) {
		var rows [][]string
		tbl.Find("tr").Each(func(_ int, tr *goquery.Selection) {
			var cells []string
			tr.Find("th, td").Each(func(_ int, cell *goquery.Selection) {
				cells = append(cells, LimpiarEspacios(cell.Text()))
			})
			if len(cells) > 0 {
				nonEmpty := false
				for _, x := range cells {
					if x != "" {
						nonEmpty = true
					}
				}
				if nonEmpty {
					rows = append(rows, cells)
				}
			}
		})
		if len(rows) > 0 {
			out = append(out, rows)
		}
	})
	return out
}

func textoResultado(doc *goquery.Document) string {
	doc.Find("style, script").Remove()
	texto := LimpiarEspacios(doc.Text())
	if i := strings.Index(texto, "Resultado de la B"); i >= 0 {
		return texto[i:]
	}
	return texto
}

func (p *SunatProveedor) seccionExtra(clave string, doc *goquery.Document) map[string]any {
	tablas := tablasDe(doc)
	switch clave {
	case "representantes_legales":
		for _, rows := range tablas {
			if len(rows) > 0 && strings.Contains(SinAcentos(strings.Join(rows[0], " ")), "cargo") {
				out := []any{}
				for _, r := range rows[1:] {
					if len(r) >= 4 {
						desde := any(nil)
						if len(r) > 4 {
							desde = r[4]
						}
						out = append(out, map[string]any{
							"tipo_documento": r[0], "nro_documento": r[1], "nombre": r[2],
							"cargo": r[3], "fecha_desde": desde})
					}
				}
				return map[string]any{"representantes": out}
			}
		}
	case "establecimientos_anexos":
		for _, rows := range tablas {
			if len(rows) > 0 && strings.Contains(SinAcentos(strings.Join(rows[0], " ")), "codigo") {
				out := []any{}
				for _, r := range rows[1:] {
					if len(r) >= 3 {
						act := any(nil)
						if len(r) > 3 && r[3] != "-" && r[3] != "" {
							act = r[3]
						}
						out = append(out, map[string]any{
							"codigo": r[0], "tipo": r[1], "direccion": r[2],
							"actividad_economica": act})
					}
				}
				return map[string]any{"establecimientos": out}
			}
		}
	case "cantidad_trabajadores":
		for _, rows := range tablas {
			if len(rows) > 0 && strings.Contains(SinAcentos(strings.Join(rows[0], " ")), "periodo") {
				out := []any{}
				for _, r := range rows[1:] {
					if len(r) >= 4 {
						n1, _ := strconv.Atoi(strings.Split(r[1], ".")[0])
						n2, _ := strconv.Atoi(strings.Split(r[2], ".")[0])
						n3, _ := strconv.Atoi(strings.Split(r[3], ".")[0])
						out = append(out, map[string]any{
							"periodo": r[0], "n_trabajadores": n1,
							"n_pensionistas": n2, "n_prestadores": n3})
					}
				}
				return map[string]any{"periodos": out}
			}
		}
	}
	// tablas a JSON plano (filas de strings)
	tabs := make([]any, 0, len(tablas))
	for _, t := range tablas {
		rowsAny := make([]any, 0, len(t))
		for _, r := range t {
			cells := make([]any, len(r))
			for i, c := range r {
				cells[i] = c
			}
			rowsAny = append(rowsAny, cells)
		}
		tabs = append(tabs, rowsAny)
	}
	return map[string]any{"texto": textoResultado(doc), "tablas": tabs}
}

// ObtenerAnexos trae solo establecimientos anexos (getLocAnex) sin pedir las demás secciones.
func (p *SunatProveedor) ObtenerAnexos(ctx context.Context, ruc, razonSocial string) (*ProviderData, error) {
	c, err := p.sesion(ctx, p.Base+"FrameCriterioBusquedaWeb.jsp")
	if err != nil {
		return nil, err
	}
	par := url.Values{}
	par.Set("nroRuc", ruc)
	par.Set("desRuc", razonSocial)
	doc, err := p.postRUC(ctx, c, "getLocAnex", par, "jcrS00Alias")
	if err != nil {
		return nil, err
	}
	seccion := p.seccionExtra("establecimientos_anexos", doc)
	data := map[string]any{"establecimientos_anexos": seccion}
	return &ProviderData{Data: data, Raw: data, Proveedor: p.Nombre()}, nil
}

func (p *SunatProveedor) ObtenerExtras(ctx context.Context, ruc, razonSocial string) (*ProviderData, error) {
	c, err := p.sesion(ctx, p.Base+"FrameCriterioBusquedaWeb.jsp")
	if err != nil {
		return nil, err
	}
	if razonSocial == "" {
		par := url.Values{}
		par.Set("nroRuc", ruc)
		par.Set("search1", ruc)
		doc0, err := p.postRUC(ctx, c, "consPorRuc", par, "FrameCriterioBusquedaWeb.jsp")
		if err != nil {
			return nil, err
		}
		raw0 := parseFicha(doc0)
		if primero, _ := raw0["Número de RUC"].(string); strings.Contains(primero, " - ") {
			razonSocial = strings.TrimSpace(primero[strings.Index(primero, " - ")+3:])
		}
	}
	secciones := map[string]any{}
	for _, ex := range extrasAcciones {
		par := url.Values{}
		par.Set("nroRuc", ruc)
		par.Set("desRuc", razonSocial)
		doc, err := p.postRUC(ctx, c, ex.Accion, par, "jcrS00Alias")
		if err != nil {
			secciones[ex.Clave] = map[string]any{"error": err.Error()}
			continue
		}
		secciones[ex.Clave] = p.seccionExtra(ex.Clave, doc)
	}
	return &ProviderData{Data: secciones, Raw: secciones, Proveedor: p.Nombre()}, nil
}

// --- Tipo de cambio SUNAT ---

type tcItem struct {
	FecPublica string `json:"fecPublica"`
	ValTipo    string `json:"valTipo"`
	CodTipo    string `json:"codTipo"`
}

func (p *SunatProveedor) ObtenerTCSunatMes(ctx context.Context, anio, mes int) (*ProviderData, error) {
	c, err := p.sesion(ctx, p.TCBase+"tcS01Alias")
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]any{
		"anio": anio, "mes": mes - 1, "token": TokenFalso(), // mes 0-based, como el JS
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost,
		p.TCBase+"tcS01Alias/listarTipoCambio", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", UA)
	req.Header.Set("Referer", p.TCBase+"tcS01Alias")
	resp, err := c.Do(req)
	if err != nil {
		return nil, &ProveedorError{fmt.Sprintf("listarTipoCambio SUNAT: %v", err), p.Nombre()}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, &ProveedorError{fmt.Sprintf("listarTipoCambio HTTP %d", resp.StatusCode), p.Nombre()}
	}
	var items []tcItem
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return nil, &ProveedorError{fmt.Sprintf("JSON SUNAT TC: %v", err), p.Nombre()}
	}
	type fila struct {
		Fecha  string
		Compra *float64
		Venta  *float64
	}
	porFecha := map[string]*fila{}
	for _, it := range items {
		f := ParseFechaSUNAT(it.FecPublica)
		if f == "" {
			continue
		}
		if _, ok := porFecha[f]; !ok {
			porFecha[f] = &fila{Fecha: f}
		}
		v, err := strconv.ParseFloat(it.ValTipo, 64)
		if err != nil {
			continue
		}
		vv := v
		if it.CodTipo == "C" {
			porFecha[f].Compra = &vv
		} else if it.CodTipo == "V" {
			porFecha[f].Venta = &vv
		}
	}
	filas := []any{}
	for _, f := range porFecha {
		if f.Compra != nil && f.Venta != nil {
			filas = append(filas, map[string]any{
				"fecha_publicacion": f.Fecha, "moneda": "USD",
				"compra": *f.Compra, "venta": *f.Venta})
		}
	}
	return &ProviderData{Data: map[string]any{"filas": filas}, Raw: items, Proveedor: p.Nombre()}, nil
}

func (p *SunatProveedor) ObtenerTCSBSRango(ctx context.Context, desde, hasta, moneda string) (*ProviderData, error) {
	return nil, &ProveedorError{"SUNAT no provee la serie SBS por rango (usar proveedor bcrp)", p.Nombre()}
}
