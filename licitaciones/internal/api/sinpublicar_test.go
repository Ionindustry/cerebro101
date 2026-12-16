package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ionindustry/cerebro101/licitaciones/internal/storage/pg"
)

type estadoSinPublicar struct {
	Estado  string   `json:"estado"`
	Motivos []motivo `json:"motivos"`
	Fuentes []struct {
		Estado            string     `json:"estado"`
		UltimaPublicacion *time.Time `json:"ultima_publicacion_fuente"`
		SinPublicarS      *int64     `json:"sin_publicar_s"`
	} `json:"fuentes"`
	Umbrales map[string]int `json:"umbrales"`
}

func consultarSinPublicar(t *testing.T, f pg.EstadoFuente) estadoSinPublicar {
	t.Helper()
	_, ts := servidor(t, &fakeRepo{fuentes: []pg.EstadoFuente{f}})
	res := get(t, ts, "/api/v1/ops/status", token)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("estado %d: %s", res.StatusCode, res.Body)
	}
	var got estadoSinPublicar
	decode(t, res, &got)
	if len(got.Fuentes) != 1 {
		t.Fatalf("una fuente: %+v", got)
	}
	return got
}

// El caso de diciembre de 2026: el motor consulta PLACSP cada pocos minutos (ingesta reciente) pero PLACSP lleva 37 h sin cambiar su cabecera.
func TestEstadoAvisaSiLaFuenteNoPublica(t *testing.T) {
	ingesta, pub := time.Now().Add(-time.Minute), time.Now().Add(-37*time.Hour)
	got := consultarSinPublicar(t, pg.EstadoFuente{Fuente: "placsp-643", UltimaOK: &ingesta, AlDia: true, UltimaPublicacion: &pub})
	if got.Estado != "degradado" || got.Fuentes[0].Estado != "degradado" {
		t.Fatalf("debe quedar degradado: %+v", got)
	}
	if len(got.Motivos) != 1 || got.Motivos[0].Codigo != "fuente_sin_publicar" || got.Motivos[0].Desde == nil || !strings.Contains(got.Motivos[0].Mensaje, "37 horas") {
		t.Fatalf("motivo fuente_sin_publicar con las horas y desde cuándo: %+v", got.Motivos)
	}
	if got.Fuentes[0].SinPublicarS == nil || *got.Fuentes[0].SinPublicarS < 36*3600 || got.Fuentes[0].UltimaPublicacion == nil {
		t.Fatalf("debe dar la fecha y los segundos sin publicar: %+v", got.Fuentes[0])
	}
	if got.Umbrales["fuente_sin_publicar_s"] != 30*3600 {
		t.Fatalf("debe anunciar el umbral: %+v", got.Umbrales)
	}
}

func TestEstadoNoAvisaPorUnaNocheOUnFinDeSemanaNormal(t *testing.T) {
	ingesta, pub := time.Now().Add(-time.Minute), time.Now().Add(-26*time.Hour) // tanda diaria (~24 h) con un par de horas de retraso
	got := consultarSinPublicar(t, pg.EstadoFuente{Fuente: "placsp-643", UltimaOK: &ingesta, AlDia: true, UltimaPublicacion: &pub})
	if got.Estado != "ok" || len(got.Motivos) != 0 || got.Fuentes[0].SinPublicarS == nil {
		t.Fatalf("26 h sin publicar (una tanda que llega tarde) no es para avisar: %+v", got)
	}
}

// Si es el motor el que no ingiere, el motivo es ese: no se añade «la fuente no publica», que culparía a la fuente sin saberlo.
func TestSinIngestaNoSeCulpaALaFuente(t *testing.T) {
	ingesta, pub := time.Now().Add(-40*time.Hour), time.Now().Add(-40*time.Hour)
	got := consultarSinPublicar(t, pg.EstadoFuente{Fuente: "placsp-643", UltimaOK: &ingesta, AlDia: true, UltimaPublicacion: &pub})
	if got.Estado != "caido" || len(got.Motivos) != 1 || got.Motivos[0].Codigo != "fuente_sin_ingesta" {
		t.Fatalf("solo el motivo de la ingesta: %+v", got)
	}
}

func TestSinFechaDeLaFuenteNoSeAvisa(t *testing.T) {
	ingesta := time.Now().Add(-time.Minute)
	got := consultarSinPublicar(t, pg.EstadoFuente{Fuente: "placsp-643", UltimaOK: &ingesta, AlDia: true})
	if got.Estado != "ok" || got.Fuentes[0].UltimaPublicacion != nil || got.Fuentes[0].SinPublicarS != nil {
		t.Fatalf("sin Last-Modified no hay aviso ni fecha: %+v", got)
	}
}
