package services

import (
	"context"
	"errors"
	"time"

	"hokasta-service/internal/providers"
	"hokasta-service/internal/store"
)

var ErrMonedaNoSoportada = errors.New("MONEDA_NO_SOPORTADA")

type TCService struct {
	st       *store.Store
	registry *providers.Registry
}

func NewTC(st *store.Store, reg *providers.Registry) *TCService {
	return &TCService{st: st, registry: reg}
}

func metaTC(row *store.TipoCambioRow, fuente string) map[string]any {
	var consultado any
	var edad any
	if row.ConsultadoAt != "" {
		if t, err := time.Parse(time.RFC3339, row.ConsultadoAt); err == nil {
			consultado = t.UTC().Format(time.RFC3339)
			edad = int(time.Since(t).Seconds())
		}
	}
	return map[string]any{
		"proveedor": row.Proveedor, "fuente": fuente,
		"consultado_at": consultado, "stale": false, "edad_segundos": edad,
	}
}

func filasSunat(data map[string]any) []store.TipoCambioRow {
	var out []store.TipoCambioRow
	arr, _ := data["filas"].([]any)
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		fecha, _ := m["fecha_publicacion"].(string)
		moneda, _ := m["moneda"].(string)
		compra, _ := m["compra"].(float64)
		venta, _ := m["venta"].(float64)
		if moneda == "" {
			moneda = "USD"
		}
		out = append(out, store.TipoCambioRow{
			Fecha: fecha, Moneda: moneda, Compra: compra, Venta: venta})
	}
	return out
}

func filasSBS(data map[string]any) []store.TipoCambioRow {
	var out []store.TipoCambioRow
	arr, _ := data["filas"].([]any)
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		fecha, _ := m["fecha_cierre"].(string)
		moneda, _ := m["moneda"].(string)
		compra, _ := m["compra"].(float64)
		venta, _ := m["venta"].(float64)
		if moneda == "" {
			moneda = "USD"
		}
		out = append(out, store.TipoCambioRow{
			Fecha: fecha, Moneda: moneda, Compra: compra, Venta: venta})
	}
	return out
}

func (s *TCService) RefrescarSunatMes(ctx context.Context, anio, mes int) (int, error) {
	var ultimoError error
	for _, prov := range s.registry.TCSunat() {
		res, err := prov.ObtenerTCSunatMes(ctx, anio, mes)
		if err != nil {
			ultimoError = err
			continue
		}
		filas := filasSunat(res.Data)
		for i := range filas {
			filas[i].Proveedor = prov.Nombre()
		}
		if err := s.st.UpsertTCSunat(ctx, filas); err != nil {
			return 0, err
		}
		return len(filas), nil
	}
	if ultimoError != nil {
		return 0, ultimoError
	}
	return 0, providers.NewProveedorError("Sin proveedores TC SUNAT configurados", "")
}

func dataTC(row *store.TipoCambioRow, solicitada, fuente string) map[string]any {
	return map[string]any{
		"moneda":              row.Moneda,
		"fecha_solicitada":    solicitada,
		"fecha_valor":         row.Fecha,
		"compra":              row.Compra,
		"venta":               row.Venta,
		"fuente":              fuente,
		"es_ultimo_publicado": row.Fecha != solicitada,
	}
}

func (s *TCService) ObtenerSunat(ctx context.Context, fecha, moneda string) (map[string]any, map[string]any, error) {
	if moneda != "USD" {
		return nil, nil, ErrMonedaNoSoportada
	}
	row, err := s.st.GetTCSunat(ctx, fecha, moneda)
	if err != nil {
		return nil, nil, err
	}
	if row == nil {
		t, _ := time.Parse("2006-01-02", fecha)
		if _, rerr := s.RefrescarSunatMes(ctx, t.Year(), int(t.Month())); rerr != nil {
			// si hay arrastre en BD se puede responder; si no, se propaga el error
			row, _ = s.st.GetTCSunatUltimo(ctx, fecha, moneda)
			if row == nil {
				return nil, nil, rerr
			}
		} else {
			row, err = s.st.GetTCSunat(ctx, fecha, moneda)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	if row == nil {
		row, err = s.st.GetTCSunatUltimo(ctx, fecha, moneda)
		if err != nil {
			return nil, nil, err
		}
	}
	if row == nil {
		return nil, nil, providers.NewProveedorError(
			"Sin TC SUNAT publicado hasta la fecha solicitada", "")
	}
	// El proveedor SUNAT conserva su nombre en la fila (fuente del dato).
	return dataTC(row, fecha, "sunat"), metaTC(row, "proveedor:"+row.Proveedor), nil
}

func (s *TCService) ObtenerSBS(ctx context.Context, fecha, moneda string) (map[string]any, map[string]any, error) {
	if moneda != "USD" {
		return nil, nil, ErrMonedaNoSoportada
	}
	row, err := s.st.GetTCSbs(ctx, fecha, moneda)
	if err != nil {
		return nil, nil, err
	}
	if row == nil {
		t, _ := time.Parse("2006-01-02", fecha)
		desde := t.AddDate(0, 0, -15).Format("2006-01-02")
		var ultimoError error
		for _, prov := range s.registry.TCSBS() {
			res, perr := prov.ObtenerTCSBSRango(ctx, desde, fecha, moneda)
			if perr != nil {
				ultimoError = perr
				continue
			}
			filas := filasSBS(res.Data)
			for i := range filas {
				filas[i].Proveedor = prov.Nombre()
			}
			if uerr := s.st.UpsertTCSbs(ctx, filas); uerr != nil {
				return nil, nil, uerr
			}
			break
		}
		row, err = s.st.GetTCSbs(ctx, fecha, moneda)
		if err != nil {
			return nil, nil, err
		}
		if row == nil && ultimoError != nil {
			// puede existir arrastre previo en BD
			row, _ = s.st.GetTCSbsUltimo(ctx, fecha, moneda)
			if row == nil {
				return nil, nil, ultimoError
			}
		}
	}
	if row == nil {
		row, err = s.st.GetTCSbsUltimo(ctx, fecha, moneda)
		if err != nil {
			return nil, nil, err
		}
	}
	if row == nil {
		return nil, nil, providers.NewProveedorError(
			"Sin TC SBS publicado hasta la fecha solicitada", "")
	}
	return dataTC(row, fecha, "sbs"), metaTC(row, "proveedor:"+row.Proveedor), nil
}
