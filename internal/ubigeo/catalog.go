// Package ubigeo provee el catálogo INEI de distritos embebido en el binario
// y el parseo de domicilios SUNAT ("<direccion> <DEP> - <PROV> - <DIST>").
package ubigeo

import (
	_ "embed"
	"encoding/csv"
	"fmt"
	"sort"
	"strings"
)

//go:embed data/ubigeo.csv
var csvData []byte

type Entry struct {
	Codigo       string
	Departamento string
	Provincia    string
	Distrito     string
}

type Catalog struct {
	entries       []Entry
	porCodigo     map[string]Entry
	porTriple     map[string]Entry
	departamentos []string // nombres canónicos, ordenados por longitud descendente
}

func Normalizar(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = acentos.Replace(s)
	s = strings.ReplaceAll(s, ".", " ")
	s = strings.Join(strings.Fields(s), " ")
	return s
}

var acentos = strings.NewReplacer(
	"Á", "A", "É", "E", "Í", "I", "Ó", "O", "Ú", "U", "Ñ", "N", "Ü", "U",
)

// normalizarConAlias aplica equivalencias conocidas (Callao) tras Normalizar.
func normalizarConAlias(s string) string {
	n := Normalizar(s)
	n = strings.ReplaceAll(n, "PROVINCIA CONSTITUCIONAL DEL CALLAO", "CALLAO")
	n = strings.ReplaceAll(n, "PROV CONST DEL CALLAO", "CALLAO")
	n = strings.Join(strings.Fields(n), " ")
	return n
}

func clave(dep, prov, dist string) string {
	return normalizarConAlias(dep) + "|" + normalizarConAlias(prov) + "|" + normalizarConAlias(dist)
}

func Load() (*Catalog, error) {
	r := csv.NewReader(strings.NewReader(string(csvData)))
	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("ubigeo embebido: %w", err)
	}
	c := &Catalog{
		porCodigo: map[string]Entry{},
		porTriple: map[string]Entry{},
	}
	deps := map[string]string{}
	for i, rec := range records {
		if i == 0 || len(rec) < 4 {
			continue
		}
		e := Entry{Codigo: strings.TrimSpace(rec[0]),
			Departamento: strings.TrimSpace(rec[1]),
			Provincia:    strings.TrimSpace(rec[2]),
			Distrito:     strings.TrimSpace(rec[3])}
		if len(e.Codigo) != 6 {
			continue
		}
		c.entries = append(c.entries, e)
		c.porCodigo[e.Codigo] = e
		c.porTriple[clave(e.Departamento, e.Provincia, e.Distrito)] = e
		deps[Normalizar(e.Departamento)] = e.Departamento
	}
	for norm, canon := range deps {
		_ = norm
		c.departamentos = append(c.departamentos, canon)
	}
	sort.Slice(c.departamentos, func(i, j int) bool {
		return len(Normalizar(c.departamentos[i])) > len(Normalizar(c.departamentos[j]))
	})
	if len(c.entries) == 0 {
		return nil, fmt.Errorf("catálogo de ubigeo vacío")
	}
	return c, nil
}

func (c *Catalog) Entries() []Entry { return c.entries }

func (c *Catalog) PorCodigo(codigo string) (Entry, bool) {
	e, ok := c.porCodigo[codigo]
	return e, ok
}

// Departamentos devuelve los nombres canónicos ordenados de más largo a más corto
// (para el matching de sufijo: "LA LIBERTAD" debe ganar a "LIMA", etc.).
func (c *Catalog) Departamentos() []string { return c.departamentos }

func (c *Catalog) Buscar(departamento, provincia, distrito string) (Entry, bool) {
	k := clave(departamento, provincia, distrito)
	if e, ok := c.porTriple[k]; ok {
		return e, true
	}
	// Alias Callao: cualquier variante que mencione CALLAO en dep/prov apunta al triple CALLAO|CALLAO|<dist>
	if strings.Contains(normalizarConAlias(departamento), "CALLAO") ||
		strings.Contains(normalizarConAlias(provincia), "CALLAO") {
		if e, ok := c.porTriple[clave("CALLAO", "CALLAO", distrito)]; ok {
			return e, true
		}
	}
	// Si el departamento no calza pero prov+dist es único, se resuelve igual.
	if e, ok := c.buscarSoloProvDist(provincia, distrito); ok {
		return e, true
	}
	return Entry{}, false
}

func (c *Catalog) buscarSoloProvDist(provincia, distrito string) (Entry, bool) {
	pn, dn := normalizarConAlias(provincia), normalizarConAlias(distrito)
	var found *Entry
	count := 0
	for _, e := range c.entries {
		if normalizarConAlias(e.Provincia) == pn && normalizarConAlias(e.Distrito) == dn {
			ee := e
			found = &ee
			count++
			if count > 1 {
				return Entry{}, false
			}
		}
	}
	if found != nil {
		return *found, true
	}
	return Entry{}, false
}
