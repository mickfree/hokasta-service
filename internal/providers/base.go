package providers

import (
	"context"
	"crypto/rand"
	"errors"
	"regexp"
	"strings"
	"time"
)

var (
	ErrNoEncontrado = errors.New("no encontrado")
	ErrRUCInvalido  = errors.New("ruc invalido")
)

type ProveedorError struct {
	Mensaje   string
	Proveedor string
}

func (e *ProveedorError) Error() string { return e.Mensaje }

func NewProveedorError(mensaje, proveedor string) *ProveedorError {
	return &ProveedorError{Mensaje: mensaje, Proveedor: proveedor}
}

type ProviderData struct {
	Data      map[string]any
	Raw       any
	Proveedor string
}

// ProveedorContribuyente es la capacidad de dominio que el ERP consume.
// Futuros proveedores (Decolecta, Facturalo, OSCE...) implementan esta interfaz.
type ProveedorContribuyente interface {
	Nombre() string
	Capacidades() []string
	ObtenerContribuyente(ctx context.Context, ruc string) (*ProviderData, error)
	BuscarPorDocumento(ctx context.Context, tipo, numero string) (*ProviderData, error)
	ObtenerExtras(ctx context.Context, ruc, razonSocial string) (*ProviderData, error)
}

// ProveedorDNI es la capacidad de identidad por DNI (ej. RENIEC vía Decolecta).
type ProveedorDNI interface {
	Nombre() string
	Capacidades() []string
	ConsultarDNI(ctx context.Context, dni string) (*ProviderData, error)
}

type ProveedorTipoCambio interface {
	Nombre() string
	Capacidades() []string
	ObtenerTCSunatMes(ctx context.Context, anio, mes int) (*ProviderData, error)
	ObtenerTCSBSRango(ctx context.Context, desde, hasta string, moneda string) (*ProviderData, error)
}

func ValidarRUC(ruc string) bool {
	if len(ruc) != 11 {
		return false
	}
	factores := []int{5, 4, 3, 2, 7, 6, 5, 4, 3, 2}
	suma := 0
	for i, f := range factores {
		d := int(ruc[i] - '0')
		if ruc[i] < '0' || ruc[i] > '9' {
			return false
		}
		suma += d * f
	}
	if ruc[10] < '0' || ruc[10] > '9' {
		return false
	}
	resto := 11 - (suma % 11)
	if resto >= 10 {
		resto -= 10
	}
	return resto == int(ruc[10]-'0')
}

func ParseFechaSUNAT(valor string) string {
	valor = strings.TrimSpace(valor)
	if valor == "" || valor == "-" {
		return ""
	}
	t, err := time.Parse("02/01/2006", valor)
	if err != nil {
		return ""
	}
	return t.Format("2006-01-02")
}

func TokenFalso() string {
	// sunatrecaptcha3.js genera localmente 52 chars [a-z0-9]; SUNAT no lo valida.
	const alfabeto = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 52)
	raw := make([]byte, 52)
	_, _ = rand.Read(raw)
	for i, v := range raw {
		b[i] = alfabeto[int(v)%len(alfabeto)]
	}
	return string(b)
}

func LimpiarEspacios(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

var acentos = strings.NewReplacer(
	"á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ñ", "n", "ü", "u",
	"Á", "A", "É", "E", "Í", "I", "Ó", "O", "Ú", "U", "Ñ", "N", "Ü", "U",
)

func SinAcentos(s string) string { return strings.ToLower(acentos.Replace(s)) }

var reSoloDigitos = regexp.MustCompile(`\D`)

func SoloDigitos(s string) string { return reSoloDigitos.ReplaceAllString(s, "") }
