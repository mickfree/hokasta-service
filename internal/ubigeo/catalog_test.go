package ubigeo

import "testing"

func mustCatalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCatalogoCargado(t *testing.T) {
	c := mustCatalog(t)
	if len(c.Entries()) < 1800 {
		t.Fatalf("se esperaban ~1890 distritos, hay %d", len(c.Entries()))
	}
	e, ok := c.PorCodigo("040104")
	if !ok || e.Distrito != "CERRO COLORADO" {
		t.Fatalf("040104 = %+v ok=%v", e, ok)
	}
	e, ok = c.Buscar("AREQUIPA", "AREQUIPA", "CERRO COLORADO")
	if !ok || e.Codigo != "040104" {
		t.Fatalf("buscar Cerro Colorado = %+v ok=%v", e, ok)
	}
	// Alias Callao: PROV. CONST. DEL CALLAO debe resolver a CALLAO|CALLAO|CALLAO
	e, ok = c.Buscar("PROV. CONST. DEL CALLAO", "PROV. CONST. DEL CALLAO", "CALLAO")
	if !ok || e.Codigo != "070101" {
		t.Fatalf("alias Callao = %+v ok=%v", e, ok)
	}
}

func TestParseDomicilio(t *testing.T) {
	c := mustCatalog(t)
	casos := []struct {
		name      string
		texto     string
		direccion string
		dep       string
		prov      string
		dist      string
		codigo    string
	}{
		{
			name:      "Cerro Colorado (aceptación R4)",
			texto:     "JR. HUANUCO NRO. 204 SEMI RURAL PACHACUTEC AREQUIPA - AREQUIPA - CERRO COLORADO",
			direccion: "JR. HUANUCO NRO. 204 SEMI RURAL PACHACUTEC",
			dep:       "AREQUIPA", prov: "AREQUIPA", dist: "CERRO COLORADO", codigo: "040104",
		},
		{
			name:      "Lima Cercado",
			texto:     "AV. JAVIER PRADO ESTE NRO. 123 LIMA - LIMA - LIMA",
			direccion: "AV. JAVIER PRADO ESTE NRO. 123",
			dep:       "LIMA", prov: "LIMA", dist: "LIMA", codigo: "150101",
		},
		{
			name:      "Callao PROV CONST",
			texto:     "CAL. BETA NRO. 147 URB. PARQUE DE LA INDUSTRIA Y COMERCIO PROV. CONST. DEL CALLAO - PROV. CONST. DEL CALLAO - CALLAO",
			direccion: "CAL. BETA NRO. 147 URB. PARQUE DE LA INDUSTRIA Y COMERCIO",
			dep:       "CALLAO", prov: "PROV. CONST. DEL CALLAO", dist: "CALLAO", codigo: "070101",
		},
		{
			name:      "La Libertad (departamento de 2 palabras)",
			texto:     "AV. ESPANA NRO. 2623 CENTRO CIVICO LA LIBERTAD - TRUJILLO - TRUJILLO",
			direccion: "AV. ESPANA NRO. 2623 CENTRO CIVICO",
			dep:       "LA LIBERTAD", prov: "TRUJILLO", dist: "TRUJILLO", codigo: "130101",
		},
		{
			name:      "Distrito con Ñ",
			texto:     "JR. UNION NRO. 100 PUNO - AZANGARO - MUÑANI",
			direccion: "JR. UNION NRO. 100",
			dep:       "PUNO", prov: "AZANGARO", dist: "MUÑANI", codigo: "210208",
		},
		{
			name:      "Sin separadores no revienta",
			texto:     "JR. LOS PINOS 123",
			direccion: "JR. LOS PINOS 123",
			dep:       "", prov: "", dist: "", codigo: "",
		},
		{
			name:      "Distrito inexistente: parsea pero sin ubigeo",
			texto:     "AV. SIEMPRE VIVA 742 LIMA - LIMA - DISTRITO INVENTADO",
			direccion: "AV. SIEMPRE VIVA 742",
			dep:       "LIMA", prov: "LIMA", dist: "DISTRITO INVENTADO", codigo: "",
		},
	}
	for _, tc := range casos {
		t.Run(tc.name, func(t *testing.T) {
			p := c.ParseDomicilio(tc.texto)
			if p.Direccion != tc.direccion || p.Departamento != tc.dep ||
				p.Provincia != tc.prov || p.Distrito != tc.dist || p.Codigo != tc.codigo {
				t.Fatalf("ParseDomicilio(%q)\n got %+v\nwant dir=%q dep=%q prov=%q dist=%q cod=%q",
					tc.texto, p, tc.direccion, tc.dep, tc.prov, tc.dist, tc.codigo)
			}
		})
	}
}
