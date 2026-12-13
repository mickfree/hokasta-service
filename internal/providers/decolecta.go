package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DecolectaProveedor consulta RENIEC vía la API de Decolecta.
// El token vive solo en el servidor (env DECOLECTA_TOKEN), nunca se expone al ERP.
// Doc: https://decolecta.gitbook.io/docs/servicios/integrations-2
type DecolectaProveedor struct {
	BaseURL string
	Token   string
	Timeout time.Duration
	Client  *http.Client // inyectable en tests
}

func NewDecolecta(baseURL, token string, timeout time.Duration) *DecolectaProveedor {
	return &DecolectaProveedor{BaseURL: baseURL, Token: token, Timeout: timeout}
}

func (p *DecolectaProveedor) Nombre() string        { return "decolecta" }
func (p *DecolectaProveedor) Capacidades() []string { return []string{"dni"} }

type decolectaDNIResponse struct {
	FirstName      string `json:"first_name"`
	FirstLastName  string `json:"first_last_name"`
	SecondLastName string `json:"second_last_name"`
	FullName       string `json:"full_name"`
	DocumentNumber string `json:"document_number"`
}

func (p *DecolectaProveedor) ConsultarDNI(ctx context.Context, dni string) (*ProviderData, error) {
	if strings.TrimSpace(p.Token) == "" {
		return nil, NewProveedorError("DECOLECTA_TOKEN no configurado", p.Nombre())
	}
	sep := "?"
	if strings.Contains(p.BaseURL, "?") {
		sep = "&"
	}
	url := p.BaseURL + sep + "numero=" + url.QueryEscape(dni)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("Authorization", "Bearer "+p.Token)
	req.Header.Set("Accept", "application/json")
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: p.Timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, NewProveedorError(fmt.Sprintf("Decolecta RENIEC: %v", err), p.Nombre())
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == 404 {
		return nil, fmt.Errorf("%w: DNI no encontrado en RENIEC", ErrNoEncontrado)
	}
	if resp.StatusCode >= 400 {
		return nil, NewProveedorError(
			fmt.Sprintf("Decolecta RENIEC HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), p.Nombre())
	}
	var r decolectaDNIResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, NewProveedorError(fmt.Sprintf("JSON Decolecta RENIEC: %v", err), p.Nombre())
	}
	nombreCompleto := strings.TrimSpace(r.FullName)
	if nombreCompleto == "" {
		partes := []string{r.FirstLastName, r.SecondLastName, r.FirstName}
		nombreCompleto = strings.Join(nonEmpty(partes), " ")
	}
	data := map[string]any{
		"nombre_completo":  nilIfEmpty(nombreCompleto),
		"nombres":          nilIfEmpty(strings.TrimSpace(r.FirstName)),
		"apellido_paterno": nilIfEmpty(strings.TrimSpace(r.FirstLastName)),
		"apellido_materno": nilIfEmpty(strings.TrimSpace(r.SecondLastName)),
		"document_number":  r.DocumentNumber,
	}
	return &ProviderData{Data: data, Raw: r, Proveedor: p.Nombre()}, nil
}

func nonEmpty(vals []string) []string {
	out := []string{}
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return out
}
