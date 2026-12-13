package providers

import (
	"strings"

	"hokasta-service/internal/config"
)

// Para sumar un proveedor nuevo (Decolecta, Facturalo, OSCE, ...):
//  1. Crea internal/providers/<nombre>.go implementando las interfaces.
//  2. Regístralo en el mapa de NewRegistry.
//  3. Agrega su nombre a la env de la capacidad (ej. PROVEEDORES_RUC=sunat,decolecta).
//
// El ERP no cambia: consume siempre el contrato de dominio /v1/...
type Registry struct {
	todos map[string]any
	cfg   *config.Config
}

func NewRegistry(cfg *config.Config) *Registry {
	sunat := NewSunat(cfg.SunatRUCBase, cfg.SunatTCBase, cfg.HTTPTimeout)
	bcrp := NewBcrp(cfg.BCRPBase, cfg.HTTPTimeout)
	decolecta := NewDecolecta(cfg.DecolectaBaseURL, cfg.DecolectaToken, cfg.HTTPTimeout)
	return &Registry{
		cfg: cfg,
		todos: map[string]any{
			"sunat":     sunat,
			"bcrp":      bcrp,
			"decolecta": decolecta,
		},
	}
}

func (r *Registry) cadena(env string) []any {
	var out []any
	for _, n := range strings.Split(env, ",") {
		if p, ok := r.todos[strings.TrimSpace(n)]; ok {
			out = append(out, p)
		}
	}
	return out
}

func (r *Registry) Contribuyentes() []ProveedorContribuyente {
	var out []ProveedorContribuyente
	for _, p := range r.cadena(r.cfg.ProveedoresRUC) {
		if prov, ok := p.(ProveedorContribuyente); ok {
			out = append(out, prov)
		}
	}
	return out
}

func (r *Registry) TCSunat() []ProveedorTipoCambio {
	var out []ProveedorTipoCambio
	for _, p := range r.cadena(r.cfg.ProveedoresTCSunat) {
		if prov, ok := p.(ProveedorTipoCambio); ok {
			out = append(out, prov)
		}
	}
	return out
}

// DNIProviders devuelve la cadena DNI configurada y con credenciales listas
// (un proveedor sin token configurado simplemente no entra a la cadena).
func (r *Registry) DNIProviders() []ProveedorDNI {
	var out []ProveedorDNI
	for _, p := range r.cadena(r.cfg.ProveedoresDNI) {
		if prov, ok := p.(ProveedorDNI); ok {
			if d, isDeco := prov.(*DecolectaProveedor); isDeco && d.Token == "" {
				continue
			}
			out = append(out, prov)
		}
	}
	return out
}

func (r *Registry) TCSBS() []ProveedorTipoCambio {
	var out []ProveedorTipoCambio
	for _, p := range r.cadena(r.cfg.ProveedoresTCSBS) {
		if prov, ok := p.(ProveedorTipoCambio); ok {
			out = append(out, prov)
		}
	}
	return out
}

func (r *Registry) Catalogo() map[string]any {
	provs := []any{}
	for name, p := range r.todos {
		var caps []string
		switch t := p.(type) {
		case ProveedorContribuyente:
			caps = t.Capacidades()
		case ProveedorDNI:
			caps = t.Capacidades()
		case ProveedorTipoCambio:
			caps = t.Capacidades()
		}
		provs = append(provs, map[string]any{"nombre": name, "capacidades": caps})
	}
	contribuyentes := []any{}
	for _, p := range r.Contribuyentes() {
		contribuyentes = append(contribuyentes, p.Nombre())
	}
	tcSunat := []any{}
	for _, p := range r.TCSunat() {
		tcSunat = append(tcSunat, p.Nombre())
	}
	tcSBS := []any{}
	for _, p := range r.TCSBS() {
		tcSBS = append(tcSBS, p.Nombre())
	}
	dni := []any{}
	for _, p := range r.DNIProviders() {
		dni = append(dni, p.Nombre())
	}
	return map[string]any{
		"proveedores": provs,
		"cadenas": map[string]any{
			"contribuyente": contribuyentes,
			"tc_sunat":      tcSunat,
			"tc_sbs":        tcSBS,
			"dni":           dni,
		},
	}
}
