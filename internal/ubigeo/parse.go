package ubigeo

import "strings"

type Parsed struct {
	Direccion    string
	Departamento string
	Provincia    string
	Distrito     string
	Codigo       string // ubigeo INEI de 6 dígitos; "" si no se resolvió
}

// sufijosDepartamento son frases que en el domicilio SUNAT aparecen como
// departamento pero cuya forma canónica es de una sola palabra (Callao).
var sufijosDepartamento = []struct{ frase, canonico string }{
	{"PROV CONST DEL CALLAO", "CALLAO"},
	{"PROVINCIA CONSTITUCIONAL DEL CALLAO", "CALLAO"},
}

// ParseDomicilio separa "<direccion> <DEP> - <PROV> - <DIST>" de derecha a izquierda.
// Sin separadores devuelve solo la dirección (sin reventar).
func (c *Catalog) ParseDomicilio(texto string) Parsed {
	texto = strings.TrimSpace(texto)
	if texto == "" {
		return Parsed{}
	}
	if !strings.Contains(texto, " - ") {
		// Sin separadores: intentar extraer solo el departamento por sufijo.
		dep, direccion := c.extraerDepartamento(texto)
		return Parsed{Direccion: direccion, Departamento: dep}
	}
	// Último tramo = distrito
	resto, distrito := cortarUltimoTramo(texto)
	// Siguiente tramo desde la derecha = provincia
	primero, provincia := cortarUltimoTramo(resto)
	dep, direccion := c.extraerDepartamento(primero)
	p := Parsed{
		Direccion:    direccion,
		Departamento: dep,
		Provincia:    strings.TrimSpace(provincia),
		Distrito:     strings.TrimSpace(distrito),
	}
	if p.Departamento != "" && p.Provincia != "" && p.Distrito != "" {
		if e, ok := c.Buscar(p.Departamento, p.Provincia, p.Distrito); ok {
			p.Codigo = e.Codigo
		}
	}
	return p
}

func cortarUltimoTramo(s string) (antes, ultimo string) {
	i := strings.LastIndex(s, " - ")
	if i < 0 {
		return s, ""
	}
	return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+3:])
}

// extraerDepartamento busca el departamento como sufijo (por tokens) del texto.
// Devuelve el nombre canónico del departamento y el texto sin ese sufijo.
func (c *Catalog) extraerDepartamento(texto string) (string, string) {
	tokens := strings.Fields(texto)
	if len(tokens) == 0 {
		return "", texto
	}
	normTokens := make([]string, len(tokens))
	for i, t := range tokens {
		normTokens[i] = Normalizar(t)
	}
	unido := strings.Join(normTokens, " ")

	// 1) Frases alias largas primero (PROV. CONST. DEL CALLAO)
	for _, suf := range sufijosDepartamento {
		fraseNorm := Normalizar(suf.frase)
		if strings.HasSuffix(unido, fraseNorm) {
			corte := len(tokens) - len(strings.Fields(fraseNorm))
			if corte < 0 {
				corte = 0
			}
			return suf.canonico, strings.Join(tokens[:corte], " ")
		}
	}
	// 2) Nombres de departamento del catálogo, más largos primero (ya ordenados así)
	for _, dep := range c.departamentos {
		depTokens := strings.Fields(Normalizar(dep))
		if len(depTokens) == 0 || len(depTokens) > len(normTokens) {
			continue
		}
		ok := true
		base := len(normTokens) - len(depTokens)
		for j, dt := range depTokens {
			if normTokens[base+j] != dt {
				ok = false
				break
			}
		}
		if ok {
			return dep, strings.Join(tokens[:base], " ")
		}
	}
	return "", texto
}
