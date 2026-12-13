package padron

import "strings"

// ArmarDireccion une los componentes del padrón omitiendo vacíos y marcadores
// de solo guiones ("-", "----") que SUNAT usa para campos vacíos.
func ArmarDireccion(componentes ...string) string {
	var partes []string
	for _, c := range componentes {
		c = strings.TrimSpace(c)
		if c == "" || strings.Trim(c, "-") == "" {
			continue
		}
		partes = append(partes, c)
	}
	return strings.Join(partes, " ")
}

// EsPlaceholder indica si un valor del padrón es vacío o solo guiones.
func EsPlaceholder(s string) bool {
	s = strings.TrimSpace(s)
	return s == "" || strings.Trim(s, "-") == ""
}
