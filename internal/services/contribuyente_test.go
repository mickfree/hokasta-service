package services

import (
	"testing"

	"hokasta-service/internal/store"
	"hokasta-service/internal/ubigeo"
)

// La dirección visible debe salir de la ficha SUNAT (con "NRO." y el número en su
// sitio), no del armado del padrón (que pone el número al final y pierde el "NRO.").
// El padrón aporta el ubigeo; su dirección armada es solo fallback sin ficha.
func TestResolverDireccionUsaFicha20413815071(t *testing.T) {
	cat, err := ubigeo.Load()
	if err != nil {
		t.Fatal(err)
	}
	parsed := cat.ParseDomicilio(
		"JR. HUANUCO NRO. 204 SEMI RURAL PACHACUTEC AREQUIPA - AREQUIPA - CERRO COLORADO")
	if parsed.Codigo != "040104" {
		t.Fatalf("parseo: código = %q, esperado 040104 (%+v)", parsed.Codigo, parsed)
	}
	// Fila real del padrón reducido para 20413815071:
	// JR.|HUANUCO|----|SEMI RURAL PACHACUTEC|204|-|-|-|-|-|
	pr := &store.PadronRuc{
		RUC: "20413815071", Ubigeo: "040104",
		TipoVia: "JR.", NombreVia: "HUANUCO", CodigoZona: "----",
		TipoZona: "SEMI RURAL PACHACUTEC", Numero: "204",
		Interior: "-", Lote: "-", DepartamentoInt: "-", Manzana: "-", Kilometro: "-",
	}
	got := resolverDireccion(parsed.Direccion, pr)
	want := "JR. HUANUCO NRO. 204 SEMI RURAL PACHACUTEC"
	if got != want {
		t.Fatalf("resolverDireccion = %q, esperado %q (formato ficha SUNAT)", got, want)
	}
}

func TestResolverDireccionFallbackPadronSinFicha(t *testing.T) {
	pr := &store.PadronRuc{
		TipoVia: "JR.", NombreVia: "HUANUCO", CodigoZona: "----",
		TipoZona: "SEMI RURAL PACHACUTEC", Numero: "204",
		Interior: "-", Lote: "-", DepartamentoInt: "-", Manzana: "-", Kilometro: "-",
	}
	got := resolverDireccion("", pr)
	if got != "JR. HUANUCO SEMI RURAL PACHACUTEC 204" {
		t.Fatalf("fallback padrón = %q", got)
	}
	if got := resolverDireccion("", nil); got != "" {
		t.Fatalf("sin ficha ni padrón = %q, esperado vacío", got)
	}
}
