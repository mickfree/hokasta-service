package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"hokasta-service/internal/config"
	"hokasta-service/internal/providers"
	"hokasta-service/internal/store"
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

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func NewContribuyente(st *store.Store, reg *providers.Registry, cfg *config.Config) *ContribuyenteService {
	return &ContribuyenteService{st: st, registry: reg, cfg: cfg, locks: map[string]*sync.Mutex{}}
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
	return map[string]any{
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
	}, nil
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
	rawBytes, _ := json.Marshal(raw)
	row := &store.Contribuyente{
		RUC: ruc,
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

func (s *ContribuyenteService) BuscarDNI(ctx context.Context, dni, tenant string) (map[string]any, map[string]any, error) {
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
			"stale": false, "edad_segundos": 0,
		}
		return res.Data, meta, nil
	}
	if ultimoError != nil {
		return nil, nil, ultimoError
	}
	return nil, nil, providers.NewProveedorError("Sin proveedores configurados", "")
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
		_ = s.st.ReplaceAnexos(ctx, ruc, anexos)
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
			if err := s.st.ReplaceAnexos(ctx, ruc, anexos); err != nil {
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
			"stale": false, "edad_segundos": 0,
		}
		return secciones, meta, nil
	}
	if ultimoError != nil {
		return nil, nil, ultimoError
	}
	return nil, nil, providers.NewProveedorError("Sin proveedores configurados", "")
}
