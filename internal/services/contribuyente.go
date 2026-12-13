package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"hokasta-service/internal/config"
	"hokasta-service/internal/padron"
	"hokasta-service/internal/providers"
	"hokasta-service/internal/store"
	"hokasta-service/internal/ubigeo"
)

var (
	ErrRUCInvalido  = errors.New("RUC_INVALIDO")
	ErrDNIInvalido  = errors.New("DNI_INVALIDO")
	ErrNoEncontrado = providers.ErrNoEncontrado
)

type ContribuyenteService struct {
	st       *store.Store
	registry *providers.Registry
	cfg      *config.Config
	catalogo *ubigeo.Catalog

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func NewContribuyente(st *store.Store, reg *providers.Registry, cfg *config.Config) *ContribuyenteService {
	cat, _ := ubigeo.Load()
	return &ContribuyenteService{st: st, registry: reg, cfg: cfg, catalogo: cat,
		locks: map[string]*sync.Mutex{}}
}

func (s *ContribuyenteService) lockFor(clave string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.locks[clave]
	if !ok {
		l = &sync.Mutex{}
		s.locks[clave] = l
	}
	return l
}

func nullVal(ns sql.NullString) any {
	if !ns.Valid {
		return nil
	}
	return ns.String
}

func parseLista(ns sql.NullString) []any {
	if !ns.Valid || ns.String == "" {
		return []any{}
	}
	var out []any
	if err := json.Unmarshal([]byte(ns.String), &out); err != nil {
		return []any{}
	}
	if out == nil {
		return []any{}
	}
	return out
}

func (s *ContribuyenteService) serializar(ctx context.Context, row *store.Contribuyente) (map[string]any, error) {
	acts, err := s.st.GetActividades(ctx, row.RUC)
	if err != nil {
		return nil, err
	}
	actList := make([]any, 0, len(acts))
	for _, a := range acts {
		actList = append(actList, map[string]any{
			"tipo": a.Tipo, "codigo": a.Codigo, "descripcion": a.Descripcion})
	}
	data := map[string]any{
		"ruc":                           row.RUC,
		"razon_social":                  nullVal(row.RazonSocial),
		"nombre_comercial":              nullVal(row.NombreComercial),
		"tipo_contribuyente":            nullVal(row.TipoContribuyente),
		"tipo_documento":                nullVal(row.TipoDocumento),
		"estado":                        nullVal(row.Estado),
		"condicion":                     nullVal(row.Condicion),
		"domicilio_fiscal":              nullVal(row.DomicilioFiscal),
		"ubigeo_codigo":                 nullVal(row.UbigeoCodigo),
		"fecha_inscripcion":             nullVal(row.FechaInscripcion),
		"fecha_inicio_actividades":      nullVal(row.FechaInicioActividades),
		"sistema_emision_comprobante":   nullVal(row.SistemaEmisionComprobante),
		"actividad_comercio_exterior":   nullVal(row.ActividadComercioExterior),
		"sistema_contabilidad":          nullVal(row.SistemaContabilidad),
		"emisor_electronico_desde":      nullVal(row.EmisorElectronicoDesde),
		"afiliado_ple_desde":            nullVal(row.AfiliadoPLEDesde),
		"actividades_economicas":        actList,
		"comprobantes_pago_autorizados": parseLista(row.ComprobantesPagoAutorizados),
		"sistema_emision_electronica":   parseLista(row.SistemaEmisionElectronica),
		"comprobantes_electronicos":     parseLista(row.ComprobantesElectronicos),
		"padrones":                      parseLista(row.Padrones),
		"direccion":                     nullVal(row.Direccion),
		"ubigeo":                        nullVal(row.UbigeoCodigo),
		"departamento":                  nullVal(row.Departamento),
		"provincia":                     nullVal(row.Provincia),
		"distrito":                      nullVal(row.Distrito),
		"ubigeo_fuente":                 nullVal(row.UbigeoFuente),
		"es_agente_retencion":           boolVal(row.EsAgenteRetencion),
		"es_agente_percepcion":          boolVal(row.EsAgentePercepcion),
		"es_buen_contribuyente":         boolVal(row.EsBuenContribuyente),
	}
	// Completa/actualiza los derivados (padron cargado después del cache, filas viejas, etc.)
	s.enriquecerData(ctx, row.RUC, data)
	return data, nil
}

func boolVal(ns sql.NullInt64) any {
	if !ns.Valid {
		return nil
	}
	return ns.Int64 == 1
}

func boolField(data map[string]any, clave string) sql.NullInt64 {
	if v, ok := data[clave].(bool); ok {
		if v {
			return sql.NullInt64{Int64: 1, Valid: true}
		}
		return sql.NullInt64{Int64: 0, Valid: true}
	}
	return sql.NullInt64{}
}

// regimenesDesdeTexto deriva los booleanos del texto libre `padrones` de la ficha.
func regimenesDesdeTexto(padrones []any) (retencion, percepcion, buen bool) {
	partes := make([]string, 0, len(padrones))
	for _, p := range padrones {
		partes = append(partes, fmt.Sprint(p))
	}
	texto := ubigeo.Normalizar(fmt.Sprint(partes))
	retencion = contieneAlguno(texto, "AGENTES DE RETENCION", "AGENTE DE RETENCION")
	percepcion = contieneAlguno(texto, "AGENTES DE PERCEPCION", "AGENTE DE PERCEPCION")
	buen = contieneAlguno(texto, "BUENOS CONTRIBUYENTES", "BUEN CONTRIBUYENTE")
	return
}

func contieneAlguno(texto string, fragmentos ...string) bool {
	for _, f := range fragmentos {
		if contains(texto, f) {
			return true
		}
	}
	return false
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// resolverDireccion decide la dirección a mostrar: manda la ficha SUNAT
// (parseo de domicilio_fiscal, formato "JR. HUANUCO NRO. 204 ..."); la dirección
// armada desde el padrón solo se usa cuando no hay ficha/dirección parseable,
// porque el padrón pone el número al final y pierde el "NRO.".
func resolverDireccion(desdeFicha string, pr *store.PadronRuc) string {
	if strings.TrimSpace(desdeFicha) != "" {
		return desdeFicha
	}
	if pr == nil {
		return ""
	}
	return padron.ArmarDireccion(pr.TipoVia, pr.NombreVia, pr.CodigoZona,
		pr.TipoZona, pr.Numero, pr.Interior, pr.Lote, pr.DepartamentoInt,
		pr.Manzana, pr.Kilometro)
}

// enriquecerData completa `data` con dirección corta, ubigeo INEI y booleanos de
// régimen. Orden ubigeo: 1) padron_ruc, 2) parseo del domicilio fiscal.
// Dirección: siempre del parseo de domicilio_fiscal de la ficha; el padrón solo
// aporta el ubigeo (y la dirección armada como fallback sin ficha).
// Booleanos: 1) padron_regimen (si hubo carga de agentes), 2) texto `padrones`.
func (s *ContribuyenteService) enriquecerData(ctx context.Context, ruc string, data map[string]any) {
	domicilio, _ := data["domicilio_fiscal"].(string)
	var parsed ubigeo.Parsed
	if s.catalogo != nil {
		parsed = s.catalogo.ParseDomicilio(domicilio)
	}

	// --- Ubigeo ---
	ubigeoCodigo := ""
	fuente := any(nil)
	direccion := parsed.Direccion
	dep, prov, dist := parsed.Departamento, parsed.Provincia, parsed.Distrito

	if pr, err := s.st.GetPadronRuc(ctx, ruc); err == nil && pr != nil &&
		len(pr.Ubigeo) == 6 && providers.SoloDigitos(pr.Ubigeo) == pr.Ubigeo {
		ubigeoCodigo = pr.Ubigeo
		fuente = "padron"
		direccion = resolverDireccion(direccion, pr)
		if s.catalogo != nil {
			if e, ok := s.catalogo.PorCodigo(pr.Ubigeo); ok {
				dep, prov, dist = e.Departamento, e.Provincia, e.Distrito
			}
		}
	} else if parsed.Codigo != "" {
		ubigeoCodigo = parsed.Codigo
		fuente = "domicilio"
	}

	if ubigeoCodigo != "" {
		data["ubigeo"] = ubigeoCodigo
		data["ubigeo_codigo"] = ubigeoCodigo
	} else {
		data["ubigeo"] = nil
		data["ubigeo_codigo"] = nil
	}
	data["ubigeo_fuente"] = fuente
	data["direccion"] = nilIfEmptyStr(direccion)
	data["departamento"] = nilIfEmptyStr(dep)
	data["provincia"] = nilIfEmptyStr(prov)
	data["distrito"] = nilIfEmptyStr(dist)

	// --- Booleanos de régimen ---
	retencion, percepcion, buen := false, false, false
	_, hayCargaAgentes, _ := s.st.GetPadronMeta(ctx, "agentes")
	if hayCargaAgentes {
		if regs, rerr := s.st.GetRegimenes(ctx, ruc); rerr == nil {
			retencion = regs["retencion"]
			percepcion = regs["percepcion"]
			buen = regs["buen_contribuyente"]
		} else {
			retencion, percepcion, buen = regimenesDesdeTexto(listaAny(data["padrones"]))
		}
	} else {
		retencion, percepcion, buen = regimenesDesdeTexto(listaAny(data["padrones"]))
	}
	data["es_agente_retencion"] = retencion
	data["es_agente_percepcion"] = percepcion
	data["es_buen_contribuyente"] = buen
}

func listaAny(v any) []any {
	if arr, ok := v.([]any); ok {
		return arr
	}
	return nil
}

func nilIfEmptyStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func metaDe(row *store.Contribuyente, fuente string, stale bool, proveedor string) map[string]any {
	var consultado any
	var edad any
	if row != nil && row.ConsultadoAt.Valid {
		if t, err := time.Parse(time.RFC3339, row.ConsultadoAt.String); err == nil {
			consultado = t.UTC().Format(time.RFC3339)
			edad = int(time.Since(t).Seconds())
		}
	}
	prov := proveedor
	if prov == "" && row != nil && row.ProveedorOrigen.Valid {
		prov = row.ProveedorOrigen.String
	}
	var provAny any
	if prov != "" {
		provAny = prov
	}
	return map[string]any{
		"proveedor": provAny, "fuente": fuente, "consultado_at": consultado,
		"stale": stale, "edad_segundos": edad,
	}
}

func strField(data map[string]any, clave string) sql.NullString {
	v := data[clave]
	if v == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: fmt.Sprint(v), Valid: true}
}

func jsonField(data map[string]any, clave string) sql.NullString {
	v := data[clave]
	if v == nil {
		return sql.NullString{String: "[]", Valid: true}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return sql.NullString{String: "[]", Valid: true}
	}
	return sql.NullString{String: string(b), Valid: true}
}

func (s *ContribuyenteService) guardar(ctx context.Context, ruc string, data map[string]any,
	raw any, proveedor string) (*store.Contribuyente, error) {
	s.enriquecerData(ctx, ruc, data)
	rawBytes, _ := json.Marshal(raw)
	row := &store.Contribuyente{
		RUC:                         ruc,
		RazonSocial:                 strField(data, "razon_social"),
		NombreComercial:             strField(data, "nombre_comercial"),
		TipoContribuyente:           strField(data, "tipo_contribuyente"),
		TipoDocumento:               strField(data, "tipo_documento"),
		Estado:                      strField(data, "estado"),
		Condicion:                   strField(data, "condicion"),
		DomicilioFiscal:             strField(data, "domicilio_fiscal"),
		UbigeoCodigo:                strField(data, "ubigeo_codigo"),
		FechaInscripcion:            strField(data, "fecha_inscripcion"),
		FechaInicioActividades:      strField(data, "fecha_inicio_actividades"),
		SistemaEmisionComprobante:   strField(data, "sistema_emision_comprobante"),
		ActividadComercioExterior:   strField(data, "actividad_comercio_exterior"),
		SistemaContabilidad:         strField(data, "sistema_contabilidad"),
		EmisorElectronicoDesde:      strField(data, "emisor_electronico_desde"),
		AfiliadoPLEDesde:            strField(data, "afiliado_ple_desde"),
		ComprobantesPagoAutorizados: jsonField(data, "comprobantes_pago_autorizados"),
		SistemaEmisionElectronica:   jsonField(data, "sistema_emision_electronica"),
		ComprobantesElectronicos:    jsonField(data, "comprobantes_electronicos"),
		Padrones:                    jsonField(data, "padrones"),
		RawJSON:                     sql.NullString{String: string(rawBytes), Valid: true},
		ProveedorOrigen:             sql.NullString{String: proveedor, Valid: true},
		Direccion:                   strField(data, "direccion"),
		Departamento:                strField(data, "departamento"),
		Provincia:                   strField(data, "provincia"),
		Distrito:                    strField(data, "distrito"),
		UbigeoFuente:                strField(data, "ubigeo_fuente"),
		EsAgenteRetencion:           boolField(data, "es_agente_retencion"),
		EsAgentePercepcion:          boolField(data, "es_agente_percepcion"),
		EsBuenContribuyente:         boolField(data, "es_buen_contribuyente"),
	}
	var acts []store.Actividad
	if lista, ok := data["actividades_economicas"].([]any); ok {
		for i, item := range lista {
			if m, ok := item.(map[string]any); ok {
				acts = append(acts, store.Actividad{
					Tipo: fmt.Sprint(m["tipo"]), Codigo: fmt.Sprint(m["codigo"]),
					Descripcion: fmt.Sprint(m["descripcion"]), Orden: i})
			}
		}
	}
	if err := s.st.UpsertContribuyente(ctx, row, acts); err != nil {
		return nil, err
	}
	return s.st.GetContribuyente(ctx, ruc)
}

func (s *ContribuyenteService) esFresco(row *store.Contribuyente, ttl time.Duration, forzar bool) bool {
	if row == nil || forzar || !row.ConsultadoAt.Valid {
		return false
	}
	t, err := time.Parse(time.RFC3339, row.ConsultadoAt.String)
	if err != nil {
		return false
	}
	return time.Since(t) <= ttl
}

func (s *ContribuyenteService) Obtener(ctx context.Context, ruc, tenant string,
	maxEdad *time.Duration, forzar bool) (map[string]any, map[string]any, error) {
	if !providers.ValidarRUC(ruc) {
		s.st.Log(ctx, tenant, "ruc", ruc, "", "validar_ruc", "error", "invalido", 0,
			"RUC con formato o dígito verificador inválido")
		return nil, nil, ErrRUCInvalido
	}
	ttl := s.cfg.RUCTTL
	if maxEdad != nil {
		ttl = *maxEdad
	}
	row, err := s.st.GetContribuyente(ctx, ruc)
	if err != nil {
		return nil, nil, err
	}
	if s.esFresco(row, ttl, forzar) {
		s.st.Log(ctx, tenant, "ruc", ruc, row.ProveedorOrigen.String, "cache", "cache", "ok", 0, "")
		data, serr := s.serializar(ctx, row)
		return data, metaDe(row, "cache", false, ""), serr
	}

	lock := s.lockFor(ruc)
	lock.Lock()
	defer lock.Unlock()

	row, err = s.st.GetContribuyente(ctx, ruc)
	if err != nil {
		return nil, nil, err
	}
	if s.esFresco(row, ttl, forzar) {
		s.st.Log(ctx, tenant, "ruc", ruc, row.ProveedorOrigen.String, "cache", "cache", "ok", 0, "")
		data, serr := s.serializar(ctx, row)
		return data, metaDe(row, "cache", false, ""), serr
	}

	var ultimoError error
	for _, prov := range s.registry.Contribuyentes() {
		inicio := time.Now()
		res, perr := prov.ObtenerContribuyente(ctx, ruc)
		duracion := time.Since(inicio).Milliseconds()
		if perr != nil {
			if errors.Is(perr, providers.ErrNoEncontrado) {
				s.st.Log(ctx, tenant, "ruc", ruc, prov.Nombre(), "obtener_contribuyente",
					"proveedor", "no_encontrado", duracion, perr.Error())
				return nil, nil, perr
			}
			ultimoError = perr
			s.st.Log(ctx, tenant, "ruc", ruc, prov.Nombre(), "obtener_contribuyente",
				"proveedor", "error_proveedor", duracion, perr.Error())
			continue
		}
		guardado, gerr := s.guardar(ctx, ruc, res.Data, res.Raw, prov.Nombre())
		if gerr != nil {
			return nil, nil, gerr
		}
		s.st.Log(ctx, tenant, "ruc", ruc, prov.Nombre(), "obtener_contribuyente",
			"proveedor", "ok", duracion, "")
		data, serr := s.serializar(ctx, guardado)
		return data, metaDe(guardado, "proveedor:"+prov.Nombre(), false, prov.Nombre()), serr
	}

	if row != nil {
		detalle := ""
		if ultimoError != nil {
			detalle = ultimoError.Error()
		}
		s.st.Log(ctx, tenant, "ruc", ruc, row.ProveedorOrigen.String, "cache_stale",
			"cache", "ok_stale", 0, detalle)
		data, serr := s.serializar(ctx, row)
		return data, metaDe(row, "cache", true, ""), serr
	}
	if ultimoError != nil {
		return nil, nil, ultimoError
	}
	return nil, nil, providers.NewProveedorError("Sin proveedores configurados", "")
}

func (s *ContribuyenteService) buscarSoloSunat(ctx context.Context, dni, tenant string) (map[string]any, map[string]any, error) {
	if len(dni) != 8 || providers.SoloDigitos(dni) != dni {
		s.st.Log(ctx, tenant, "documento", dni, "", "buscar_por_documento", "error", "invalido", 0,
			"DNI debe tener 8 dígitos")
		return nil, nil, ErrDNIInvalido
	}
	var ultimoError error
	for _, prov := range s.registry.Contribuyentes() {
		inicio := time.Now()
		res, perr := prov.BuscarPorDocumento(ctx, "1", dni)
		duracion := time.Since(inicio).Milliseconds()
		if perr != nil {
			if errors.Is(perr, providers.ErrNoEncontrado) {
				s.st.Log(ctx, tenant, "documento", dni, prov.Nombre(), "buscar_por_documento",
					"proveedor", "no_encontrado", duracion, perr.Error())
				return nil, nil, perr
			}
			ultimoError = perr
			continue
		}
		s.st.Log(ctx, tenant, "documento", dni, prov.Nombre(), "buscar_por_documento",
			"proveedor", "ok", duracion, "")
		meta := map[string]any{
			"proveedor": prov.Nombre(), "fuente": "proveedor:" + prov.Nombre(),
			"consultado_at": time.Now().UTC().Format(time.RFC3339),
			"stale":         false, "edad_segundos": 0,
		}
		return res.Data, meta, nil
	}
	if ultimoError != nil {
		return nil, nil, ultimoError
	}
	return nil, nil, providers.NewProveedorError("Sin proveedores configurados", "")
}

// BuscarDNI compone SUNAT (RUCs vinculados) + RENIEC (nombres, vía proveedores DNI
// cacheados 180 días). Si RENIEC no está configurado o falla, responde igual con lo
// de SUNAT y nombre_completo desde el contribuyente vinculado (o null).
func (s *ContribuyenteService) BuscarDNI(ctx context.Context, dni, tenant string) (map[string]any, map[string]any, error) {
	sunatData, sunatMeta, sunatErr := s.buscarSoloSunat(ctx, dni, tenant)
	if errors.Is(sunatErr, ErrDNIInvalido) {
		return nil, nil, sunatErr
	}
	sunatEncontrado := sunatErr == nil && sunatData != nil
	if sunatEncontrado {
		if _, ok := sunatData["contribuyentes"]; !ok {
			sunatData["contribuyentes"] = []any{}
		}
	}

	// --- RENIEC: cache primero, luego proveedores configurados ---
	var reniecData map[string]any
	var reniecProveedor, reniecFuente string
	if cache, _ := s.st.GetDNICache(ctx, dni); cache != nil {
		if t, perr := time.Parse(time.RFC3339, cache.ConsultadoAt); perr == nil &&
			time.Since(t) <= 180*24*time.Hour {
			reniecData = map[string]any{
				"nombre_completo":  nilIfEmptyStr(cache.NombreCompleto),
				"nombres":          nilIfEmptyStr(cache.Nombres),
				"apellido_paterno": nilIfEmptyStr(cache.ApellidoPaterno),
				"apellido_materno": nilIfEmptyStr(cache.ApellidoMaterno),
			}
			reniecProveedor = cache.Proveedor
			reniecFuente = "reniec:cache"
		}
	}
	var reniecErr error
	if reniecData == nil {
		for _, prov := range s.registry.DNIProviders() {
			res, perr := prov.ConsultarDNI(ctx, dni)
			if perr != nil {
				reniecErr = perr
				continue
			}
			reniecData = res.Data
			reniecProveedor = prov.Nombre()
			reniecFuente = "reniec:" + prov.Nombre()
			_ = s.st.UpsertDNICache(ctx, &store.DniCache{
				DNI:             dni,
				NombreCompleto:  strOf(res.Data["nombre_completo"]),
				Nombres:         strOf(res.Data["nombres"]),
				ApellidoPaterno: strOf(res.Data["apellido_paterno"]),
				ApellidoMaterno: strOf(res.Data["apellido_materno"]),
				Proveedor:       prov.Nombre(),
			})
			break
		}
	}

	if !sunatEncontrado && reniecData == nil {
		if sunatErr != nil && !errors.Is(sunatErr, providers.ErrNoEncontrado) {
			return nil, nil, sunatErr
		}
		if reniecErr != nil && !errors.Is(reniecErr, providers.ErrNoEncontrado) {
			// RENIEC falló por error de proveedor y SUNAT no encontró nada:
			// se reporta como no encontrado solo si SUNAT respondió no-encontrado.
			if errors.Is(sunatErr, providers.ErrNoEncontrado) {
				return nil, nil, fmt.Errorf("%w: DNI sin RUC vinculado y sin registro RENIEC",
					providers.ErrNoEncontrado)
			}
		}
		return nil, nil, fmt.Errorf("%w: DNI sin RUC vinculado y sin registro RENIEC",
			providers.ErrNoEncontrado)
	}

	data := sunatData
	if data == nil {
		data = map[string]any{
			"tipo_documento": "1", "nro_documento": dni, "contribuyentes": []any{},
		}
	}
	if reniecData != nil {
		data["nombre_completo"] = reniecData["nombre_completo"]
		data["nombres"] = reniecData["nombres"]
		data["apellido_paterno"] = reniecData["apellido_paterno"]
		data["apellido_materno"] = reniecData["apellido_materno"]
	} else {
		data["nombre_completo"] = nombreDesdeContribuyentes(data)
		data["nombres"] = nil
		data["apellido_paterno"] = nil
		data["apellido_materno"] = nil
	}

	meta := sunatMeta
	if meta == nil {
		meta = map[string]any{
			"proveedor": nil, "fuente": "sin_sunat",
			"consultado_at": time.Now().UTC().Format(time.RFC3339),
			"stale":         false, "edad_segundos": 0,
		}
	}
	if reniecData != nil {
		if sunatEncontrado {
			meta["fuente"] = fmt.Sprint(meta["fuente"]) + "+" + reniecFuente
		} else {
			meta["fuente"] = "proveedor:" + reniecFuente
			meta["consultado_at"] = time.Now().UTC().Format(time.RFC3339)
		}
		if reniecProveedor != "" {
			meta["proveedor"] = reniecProveedor
		}
	}
	s.st.Log(ctx, tenant, "documento", dni, reniecProveedor, "buscar_documento",
		"mixto", "ok", 0, "")
	return data, meta, nil
}

func strOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func nombreDesdeContribuyentes(data map[string]any) any {
	arr, _ := data["contribuyentes"].([]any)
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			if n, ok := m["nombre"].(string); ok && strings.TrimSpace(n) != "" {
				return n
			}
		}
	}
	return nil
}

func listaDeMapas(v any, clave string) []map[string]any {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	arr, ok := m[clave].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		if mm, ok := item.(map[string]any); ok {
			out = append(out, mm)
		}
	}
	return out
}

func fichasTokens(texto string) map[string]bool {
	out := map[string]bool{}
	for _, tok := range strings.Fields(ubigeo.Normalizar(texto)) {
		if tok == "NRO" || tok == "SN" {
			continue
		}
		out[tok] = true
	}
	return out
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for tok := range a {
		if b[tok] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// enriquecerAnexos agrega direccion_corta/ubigeo/departamento/provincia/distrito a cada
// anexo: primero por match contra padron_anexo (sin código de establecimiento en el
// archivo, se cruza por ubigeo candidato + similitud de dirección), si no por parseo.
func (s *ContribuyenteService) enriquecerAnexos(ctx context.Context, ruc string, anexos []map[string]any) []map[string]any {
	rowsPadron, _ := s.st.GetPadronAnexos(ctx, ruc)
	for _, anexo := range anexos {
		original, _ := anexo["direccion"].(string)
		var parsed ubigeo.Parsed
		if s.catalogo != nil {
			parsed = s.catalogo.ParseDomicilio(original)
		}
		corta := parsed.Direccion
		if corta == "" {
			corta = original
		}
		anexo["direccion_corta"] = nilIfEmptyStr(corta)
		anexo["ubigeo"] = nilIfEmptyStr(parsed.Codigo)
		anexo["departamento"] = nilIfEmptyStr(parsed.Departamento)
		anexo["provincia"] = nilIfEmptyStr(parsed.Provincia)
		anexo["distrito"] = nilIfEmptyStr(parsed.Distrito)

		if len(rowsPadron) == 0 {
			continue
		}
		tokensFicha := fichasTokens(corta)
		var mejor *store.PadronAnexo
		mejorScore := 0.45
		for i := range rowsPadron {
			r := &rowsPadron[i]
			ensamblada := padron.ArmarDireccion(r.TipoVia, r.NombreVia, r.CodigoZona,
				r.TipoZona, r.Numero, r.Kilometro, r.Interior, r.Lote,
				r.DepartamentoInt, r.Manzana)
			score := jaccard(tokensFicha, fichasTokens(ensamblada))
			if parsed.Codigo != "" && r.Ubigeo == parsed.Codigo {
				score += 0.05
			}
			if score >= mejorScore {
				mejorScore = score
				mejor = r
			}
		}
		if mejor != nil && len(mejor.Ubigeo) == 6 {
			anexo["ubigeo"] = mejor.Ubigeo
			if s.catalogo != nil {
				if e, ok := s.catalogo.PorCodigo(mejor.Ubigeo); ok {
					anexo["departamento"] = e.Departamento
					anexo["provincia"] = e.Provincia
					anexo["distrito"] = e.Distrito
				}
			}
		}
	}
	return anexos
}

func aAny(maps []map[string]any) []any {
	out := make([]any, len(maps))
	for i, m := range maps {
		out[i] = m
	}
	return out
}

// proveedorAnexos es la capacidad opcional para traer solo anexos (endpoint /full).
type proveedorAnexos interface {
	ObtenerAnexos(ctx context.Context, ruc, razonSocial string) (*providers.ProviderData, error)
}

// ObtenerFull devuelve la ficha normal + establecimientos_anexos (sin el resto de extras).
func (s *ContribuyenteService) ObtenerFull(ctx context.Context, ruc, tenant string,
	maxEdad *time.Duration, forzar bool) (map[string]any, map[string]any, error) {
	data, meta, err := s.Obtener(ctx, ruc, tenant, maxEdad, forzar)
	if err != nil {
		return nil, nil, err
	}
	razon, _ := data["razon_social"].(string)
	seccion := map[string]any{"establecimientos": []any{}}
	var ultimoError error
	for _, prov := range s.registry.Contribuyentes() {
		pa, ok := prov.(proveedorAnexos)
		if !ok {
			continue
		}
		res, perr := pa.ObtenerAnexos(ctx, ruc, razon)
		if perr != nil {
			ultimoError = perr
			continue
		}
		if sec, ok := res.Data["establecimientos_anexos"].(map[string]any); ok {
			seccion = sec
			ultimoError = nil
		}
		break
	}
	if ultimoError != nil {
		seccion["error"] = ultimoError.Error()
	}
	if anexos := listaDeMapas(seccion, "establecimientos"); len(anexos) > 0 {
		enriquecidos := s.enriquecerAnexos(ctx, ruc, anexos)
		seccion["establecimientos"] = aAny(enriquecidos)
		_ = s.st.ReplaceAnexos(ctx, ruc, enriquecidos)
	}
	data["establecimientos_anexos"] = seccion
	return data, meta, nil
}

func (s *ContribuyenteService) ObtenerExtras(ctx context.Context, ruc, tenant string) (map[string]any, map[string]any, error) {
	dataRUC, _, err := s.Obtener(ctx, ruc, tenant, nil, false)
	if err != nil {
		return nil, nil, err
	}
	razon, _ := dataRUC["razon_social"].(string)
	var ultimoError error
	for _, prov := range s.registry.Contribuyentes() {
		inicio := time.Now()
		res, perr := prov.ObtenerExtras(ctx, ruc, razon)
		if perr != nil {
			ultimoError = perr
			continue
		}
		secciones := res.Data
		if reps := listaDeMapas(secciones["representantes_legales"], "representantes"); len(reps) > 0 {
			if err := s.st.ReplaceRepresentantes(ctx, ruc, reps); err != nil {
				return nil, nil, err
			}
		}
		if anexos := listaDeMapas(secciones["establecimientos_anexos"], "establecimientos"); len(anexos) > 0 {
			enriquecidos := s.enriquecerAnexos(ctx, ruc, anexos)
			if sec, ok := secciones["establecimientos_anexos"].(map[string]any); ok {
				sec["establecimientos"] = aAny(enriquecidos)
			}
			if err := s.st.ReplaceAnexos(ctx, ruc, enriquecidos); err != nil {
				return nil, nil, err
			}
		}
		if periodos := listaDeMapas(secciones["cantidad_trabajadores"], "periodos"); len(periodos) > 0 {
			if err := s.st.ReplaceTrabajadores(ctx, ruc, periodos); err != nil {
				return nil, nil, err
			}
		}
		s.st.Log(ctx, tenant, "extras", ruc, prov.Nombre(), "obtener_extras",
			"proveedor", "ok", time.Since(inicio).Milliseconds(), "")
		meta := map[string]any{
			"proveedor": prov.Nombre(), "fuente": "proveedor:" + prov.Nombre(),
			"consultado_at": time.Now().UTC().Format(time.RFC3339),
			"stale":         false, "edad_segundos": 0,
		}
		return secciones, meta, nil
	}
	if ultimoError != nil {
		return nil, nil, ultimoError
	}
	return nil, nil, providers.NewProveedorError("Sin proveedores configurados", "")
}
