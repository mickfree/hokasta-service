package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDecolectaConsultarDNI(t *testing.T) {
	var gotAuth, gotNumero string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotNumero = r.URL.Query().Get("numero")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"first_name":"ROXANA KARINA","first_last_name":"DELGADO","second_last_name":"HUAMANI","full_name":"DELGADO HUAMANI ROXANA KARINA","document_number":"46027897"}`))
	}))
	defer srv.Close()

	p := NewDecolecta(srv.URL+"/v1/reniec/dni", "tok_test", 5*time.Second)
	res, err := p.ConsultarDNI(context.Background(), "46027897")
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tok_test" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotNumero != "46027897" {
		t.Fatalf("numero = %q", gotNumero)
	}
	if res.Data["nombre_completo"] != "DELGADO HUAMANI ROXANA KARINA" ||
		res.Data["nombres"] != "ROXANA KARINA" ||
		res.Data["apellido_paterno"] != "DELGADO" ||
		res.Data["apellido_materno"] != "HUAMANI" {
		t.Fatalf("data inesperada: %v", res.Data)
	}
}

func TestDecolecta404ySinToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"error":"not found"}`))
	}))
	defer srv.Close()
	p := NewDecolecta(srv.URL, "tok_test", 5*time.Second)
	if _, err := p.ConsultarDNI(context.Background(), "00000000"); !errors.Is(err, ErrNoEncontrado) {
		t.Fatalf("esperaba ErrNoEncontrado, got %v", err)
	}
	p2 := NewDecolecta(srv.URL, "", 5*time.Second)
	if _, err := p2.ConsultarDNI(context.Background(), "46027897"); err == nil {
		t.Fatal("sin token debía fallar")
	}
}
