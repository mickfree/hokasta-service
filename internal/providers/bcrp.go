package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

var seriesSBS = map[string][2]string{"USD": {"PD04639PD", "PD04640PD"}}

var mesesES = map[string]int{
	"Ene": 1, "Feb": 2, "Mar": 3, "Abr": 4, "May": 5, "Jun": 6,
	"Jul": 7, "Ago": 8, "Sep": 9, "Oct": 10, "Nov": 11, "Dic": 12,
}

func parsePeriodoBCRP(nombre string) string {
	parts := strings.FieldsFunc(nombre, func(r rune) bool { return r == '.' || r == ' ' })
	if len(parts) != 3 {
		return ""
	}
	mes, ok := mesesES[strings.Title(strings.ToLower(parts[1]))] //nolint:staticcheck
	if !ok {
		return ""
	}
	dia, err1 := atoi(parts[0])
	anio, err2 := atoi(parts[2])
	if err1 != nil || err2 != nil {
		return ""
	}
	return time.Date(2000+anio, time.Month(mes), dia, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
}

func atoi(s string) (int, error) {
	n := 0
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			return 0, fmt.Errorf("no numérico: %s", s)
		}
		n = n*10 + int(ch-'0')
	}
	return n, nil
}

type BcrpProveedor struct {
	Base    string
	Timeout time.Duration
}

func NewBcrp(base string, timeout time.Duration) *BcrpProveedor {
	return &BcrpProveedor{Base: base, Timeout: timeout}
}

func (p *BcrpProveedor) Nombre() string        { return "bcrp" }
func (p *BcrpProveedor) Capacidades() []string { return []string{"tc_sbs"} }

type bcrpPayload struct {
	Periods []struct {
		Name   string   `json:"name"`
		Values []string `json:"values"`
	} `json:"periods"`
}

func (p *BcrpProveedor) ObtenerTCSBSRango(ctx context.Context, desde, hasta, moneda string) (*ProviderData, error) {
	codigos, ok := seriesSBS[strings.ToUpper(moneda)]
	if !ok {
		return nil, &ProveedorError{fmt.Sprintf("Moneda %s no soportada por BcrpProveedor en MVP", moneda), p.Nombre()}
	}
	url := fmt.Sprintf("%s/%s-%s/json/%s/%s/esp", p.Base, codigos[0], codigos[1], desde, hasta)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("User-Agent", "hokasta-service/0.1")
	client := &http.Client{Timeout: p.Timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, &ProveedorError{fmt.Sprintf("BCRPData: %v", err), p.Nombre()}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, &ProveedorError{fmt.Sprintf("BCRPData HTTP %d", resp.StatusCode), p.Nombre()}
	}
	var payload bcrpPayload
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, &ProveedorError{fmt.Sprintf("JSON BCRP: %v", err), p.Nombre()}
	}
	filas := []any{}
	for _, per := range payload.Periods {
		fecha := parsePeriodoBCRP(per.Name)
		if fecha == "" || len(per.Values) < 2 || per.Values[0] == "n.d." || per.Values[1] == "n.d." {
			continue
		}
		compra, err1 := parseFloat(per.Values[0])
		venta, err2 := parseFloat(per.Values[1])
		if err1 != nil || err2 != nil {
			continue
		}
		filas = append(filas, map[string]any{
			"fecha_cierre": fecha, "moneda": strings.ToUpper(moneda),
			"compra": compra, "venta": venta})
	}
	return &ProviderData{Data: map[string]any{"filas": filas}, Raw: payload, Proveedor: p.Nombre()}, nil
}

func parseFloat(s string) (float64, error) {
	var v float64
	_, err := fmt.Sscan(s, &v)
	return v, err
}

func (p *BcrpProveedor) ObtenerTCSunatMes(ctx context.Context, anio, mes int) (*ProviderData, error) {
	return nil, &ProveedorError{"BCRP no provee el calendario SUNAT (usar proveedor sunat)", p.Nombre()}
}

// Métodos de la capacidad de contribuyente: no aplican a BCRP.
func (p *BcrpProveedor) ObtenerContribuyente(ctx context.Context, ruc string) (*ProviderData, error) {
	return nil, &ProveedorError{"BCRP no provee fichas RUC", p.Nombre()}
}
func (p *BcrpProveedor) BuscarPorDocumento(ctx context.Context, tipo, numero string) (*ProviderData, error) {
	return nil, &ProveedorError{"BCRP no provee búsqueda por documento", p.Nombre()}
}
func (p *BcrpProveedor) ObtenerExtras(ctx context.Context, ruc, razonSocial string) (*ProviderData, error) {
	return nil, &ProveedorError{"BCRP no provee extras SUNAT", p.Nombre()}
}
