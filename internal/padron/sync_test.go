package padron

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestLectorFilasDesdeZip(t *testing.T) {
	dir := t.TempDir()
	ruta := filepath.Join(dir, "agentes.zip")
	f, err := os.Create(ruta)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("data.txt")
	// Header + 2 filas en ISO-8859-1 (Ó = 0xD3), líneas terminadas solo en \r (como SUNAT)
	_, _ = w.Write([]byte("Ruc|Nombre/Razon|A partir del|Resolucion|\r"))
	_, _ = w.Write([]byte("20512081372|NEGOCIACI\xd3N KIO|01/09/2026|RS D.S.131-2026|\r"))
	_, _ = w.Write([]byte("20613483749|CORPORACION AREMCO|01/09/2026|RS D.S.131-2026|\r"))
	_ = zw.Close()
	_ = f.Close()

	rc, err := abrirTxtEnZip(ruta)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	scan := nuevoScanner(rc)
	if !scan.Scan() {
		t.Fatalf("header: %v", scan.Err())
	}
	header := scan.Text()
	idx, err := mapearCabecera(header, specRegimen)
	if err != nil {
		t.Fatal(err)
	}
	src := nuevoLectorFilas(scan, idx, specRegimen.Columnas,
		"percepcion", "2026-12-13T00:00:00Z")
	if !src.Next() {
		t.Fatalf("primera fila no leída (err=%v)", src.Err())
	}
	vals, _ := src.Values()
	if vals[0] != "20512081372" || vals[1] != "percepcion" || vals[2] != "2026-09-01" {
		t.Fatalf("fila1 inesperada: %v", vals)
	}
	if !src.Next() {
		t.Fatalf("segunda fila no leída (err=%v)", src.Err())
	}
	if src.Next() {
		t.Fatal("debía terminar después de 2 filas")
	}
	if src.total != 2 {
		t.Fatalf("total=%d", src.total)
	}
}

func TestMapearCabeceraPadronRUC(t *testing.T) {
	header := "RUC|NOMBRE O RAZÓN SOCIAL|ESTADO DEL CONTRIBUYENTE|CONDICIÓN DE DOMICILIO|UBIGEO|TIPO DE VÍA|NOMBRE DE VÍA|CÓDIGO DE ZONA|TIPO DE ZONA|NÚMERO|INTERIOR|LOTE|DEPARTAMENTO|MANZANA|KILÓMETRO|"
	idx, err := mapearCabecera(header, specPadronRUC)
	if err != nil {
		t.Fatal(err)
	}
	esperado := map[string]int{
		"ruc": 0, "razon_social": 1, "estado": 2, "condicion": 3, "ubigeo": 4,
		"tipo_via": 5, "nombre_via": 6, "codigo_zona": 7, "tipo_zona": 8,
		"numero": 9, "interior": 10, "lote": 11, "departamento_int": 12,
		"manzana": 13, "kilometro": 14,
	}
	for col, pos := range esperado {
		if idx[col] != pos {
			t.Errorf("columna %s: idx=%d, esperado %d (idx=%v)", col, idx[col], pos, idx)
		}
	}
}

func TestMapearCabeceraAnexo(t *testing.T) {
	header := " RUC|UBIGEO|TIPO DE VÍA|NOMBRE DE VÍA|CÓDIGO DE ZONA|TIPO DE ZONA|NÚMERO|KILÓMETRO|INTERIOR|LOTE|DEPARTAMENTO|MANZANA|"
	idx, err := mapearCabecera(header, specPadronAnexo)
	if err != nil {
		t.Fatal(err)
	}
	if idx["kilometro"] != 7 || idx["interior"] != 8 || idx["departamento_int"] != 10 {
		t.Fatalf("mapeo anexo inesperado: %v", idx)
	}
}

func TestMapearCabeceraAgentes(t *testing.T) {
	idx, err := mapearCabecera("Ruc|Nombre/Razon|A partir del|Resolucion|", specRegimen)
	if err != nil {
		t.Fatal(err)
	}
	if idx["ruc"] != 0 || idx["desde"] != 2 || idx["resolucion"] != 3 {
		t.Fatalf("mapeo agentes inesperado: %v", idx)
	}
}

func TestValoresLineaPadronRUC(t *testing.T) {
	header := "RUC|NOMBRE O RAZÓN SOCIAL|ESTADO DEL CONTRIBUYENTE|CONDICIÓN DE DOMICILIO|UBIGEO|TIPO DE VÍA|NOMBRE DE VÍA|CÓDIGO DE ZONA|TIPO DE ZONA|NÚMERO|INTERIOR|LOTE|DEPARTAMENTO|MANZANA|KILÓMETRO|"
	idx, err := mapearCabecera(header, specPadronRUC)
	if err != nil {
		t.Fatal(err)
	}
	linea := "20413815071|LO JUSTO S.A.C.|ACTIVO|HABIDO|040104|JR.|HUANUCO|----|SEMI RURAL PACHACUTEC|204|-|-|-|-|-|"
	vals := valoresLinea(linea, idx, specPadronRUC.Columnas, "", "2026-12-13T00:00:00Z")
	porCol := map[string]any{}
	for i, col := range specPadronRUC.Columnas {
		porCol[col] = vals[i]
	}
	if porCol["ruc"] != "20413815071" || porCol["ubigeo"] != "040104" ||
		porCol["nombre_via"] != "HUANUCO" || porCol["numero"] != "204" {
		t.Fatalf("valores inesperados: %v", porCol)
	}
	if porCol["actualizado_at"] != "2026-12-13T00:00:00Z" {
		t.Fatalf("actualizado_at = %v", porCol["actualizado_at"])
	}
}

func TestValoresLineaAgentes(t *testing.T) {
	idx, _ := mapearCabecera("Ruc|Nombre/Razon|A partir del|Resolucion|", specRegimen)
	vals := valoresLinea("20512081372|NEGOCIACION KIO|01/09/2026|RS D.S.131-2026|",
		idx, specRegimen.Columnas, "percepcion", "2026-12-13T00:00:00Z")
	// columnas: ruc, regimen, desde, resolucion
	if vals[0] != "20512081372" || vals[1] != "percepcion" ||
		vals[2] != "2026-09-01" || vals[3] != "RS D.S.131-2026" {
		t.Fatalf("valores agentes inesperados: %v", vals)
	}
}

func TestArmarDireccionPadron(t *testing.T) {
	got := ArmarDireccion("JR.", "HUANUCO", "----", "SEMI RURAL PACHACUTEC", "204", "-", "-", "-", "-", "-")
	if got != "JR. HUANUCO SEMI RURAL PACHACUTEC 204" {
		t.Fatalf("ArmarDireccion = %q", got)
	}
	if EsPlaceholder("----") != true || EsPlaceholder("204") != false {
		t.Fatal("EsPlaceholder incorrecto")
	}
}
