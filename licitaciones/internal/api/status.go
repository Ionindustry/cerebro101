package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/ionindustry/cerebro101/licitaciones/internal/storage/pg"
)

// Umbrales del estado del motor (contrato: EstadoMotor.umbrales); de momento fijos.
const (
	frescuraObjetivo = 2 * time.Hour
	fuenteCaida      = 6 * time.Hour
	pingLento        = 2 * time.Second
	// fuenteSinPublicar: cuánto puede pasar sin que la fuente cambie su cabecera antes de avisar. PLACSP regenera su sindicación UNA vez al día, hacia
	// las 20:15 (también en fin de semana: oct-dic 2026 hay expedientes todos los días), así que su Last-Modified sano llega a ~24 h justo antes de la
	// tanda siguiente. 30 h = la tanda diaria + 6 h de margen: avisa la misma noche en que falta una tanda, no por un retraso de minutos.
	fuenteSinPublicar = 30 * time.Hour
)

type motivo struct {
	Componente string  `json:"componente"`
	Codigo     string  `json:"codigo"`
	Severidad  string  `json:"severidad"`
	Mensaje    string  `json:"mensaje"`
	Desde      *string `json:"desde"`
}

type estadoFuente struct {
	Fuente                string     `json:"fuente"`
	Estado                string     `json:"estado"`
	UltimaIngestaCorrecta *time.Time `json:"ultima_ingesta_correcta"`
	AntiguedadS           *int64     `json:"antiguedad_s"`
	ObjetivoFrescuraS     int64      `json:"objetivo_frescura_s"`
	Documentos            *int       `json:"expedientes"`               // null si aún no se han contado (recién arrancada la API)
	AlDia                 bool       `json:"al_dia"`                    // false: el ingestor se está poniendo al día de días atrasados (tras una parada)
	UltimaPublicacion     *time.Time `json:"ultima_publicacion_fuente"` // último cambio de la cabecera según la fuente; null si no lo dice
	SinPublicarS          *int64     `json:"sin_publicar_s"`            // segundos desde ultima_publicacion_fuente
}

type estadoComponente struct {
	Nombre       string    `json:"nombre"`
	Estado       string    `json:"estado"`
	ComprobadoEn time.Time `json:"comprobado_en"`
	LatenciaMS   *int64    `json:"latencia_ms"`
}

func peor(a, b string) string {
	rank := map[string]int{"ok": 0, "degradado": 1, "caido": 2}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// estado calcula la instantánea del motor con lo que esta API conoce: la base y el último punto de control de cada fuente. Los demás
// componentes (almacén, bus, retraso de los consumidores) se añadirán cuando la API los consulte.
func (s *Server) estado(w http.ResponseWriter, r *http.Request) {
	now := s.Now().UTC()
	out := map[string]any{
		"estado": "ok", "calculado_en": now, "alcance": "resumen",
		"umbrales": map[string]any{"frescura_objetivo_s": int(frescuraObjetivo.Seconds()), "fuente_caida_s": int(fuenteCaida.Seconds()),
			"fuente_sin_publicar_s": int(fuenteSinPublicar.Seconds())},
	}
	global := "ok"
	motivos := []motivo{}

	comp := estadoComponente{Nombre: "postgres", Estado: "ok", ComprobadoEn: now}
	if d, err := s.Repo.Ping(r.Context()); err != nil {
		comp.Estado = "caido"
		motivos = append(motivos, motivo{Componente: "postgres", Codigo: "componente_no_responde", Severidad: "caido", Mensaje: "La base de datos no responde."})
		s.Log.Warn("estado: la base no responde", "error", err)
	} else {
		ms := d.Milliseconds()
		comp.LatenciaMS = &ms
		if d > pingLento {
			comp.Estado = "degradado"
			motivos = append(motivos, motivo{Componente: "postgres", Codigo: "componente_no_responde", Severidad: "degradado", Mensaje: "La base de datos responde con lentitud."})
		}
	}
	global = peor(global, comp.Estado)
	out["componentes"] = []estadoComponente{comp}

	fuentes := []estadoFuente{}
	if comp.Estado != "caido" {
		fs, err := s.Repo.Fuentes(r.Context())
		if err != nil {
			s.internal(w, r, err)
			return
		}
		for _, f := range fs {
			ef := estadoFuente{Fuente: fuenteExterna(f.Fuente), Estado: "ok", UltimaIngestaCorrecta: f.UltimaOK, ObjetivoFrescuraS: int64(frescuraObjetivo.Seconds()), AlDia: f.AlDia}
			if f.Expediente != pg.SinContar {
				n := f.Expediente
				ef.Documentos = &n
			}
			if f.UltimaOK == nil {
				ef.Estado = "degradado"
				motivos = append(motivos, motivo{Componente: ef.Fuente, Codigo: "fuente_sin_ingesta", Severidad: "degradado", Mensaje: "La fuente no tiene todavía una ingesta completa."})
			} else {
				age := now.Sub(*f.UltimaOK)
				sec := int64(age.Seconds())
				ef.AntiguedadS = &sec
				switch {
				case age > fuenteCaida:
					ef.Estado = "caido"
					motivos = append(motivos, motivo{Componente: ef.Fuente, Codigo: "fuente_sin_ingesta", Severidad: "caido", Mensaje: "La fuente lleva más de 6 horas sin ingesta."})
				case age > frescuraObjetivo:
					ef.Estado = "degradado"
					motivos = append(motivos, motivo{Componente: ef.Fuente, Codigo: "frescura_fuera_de_objetivo", Severidad: "degradado", Mensaje: "La última ingesta supera el objetivo de frescura (2 horas)."})
				}
			}
			if f.UltimaPublicacion != nil {
				ef.UltimaPublicacion = f.UltimaPublicacion
				sp := int64(now.Sub(*f.UltimaPublicacion).Seconds())
				ef.SinPublicarS = &sp
				// Solo si el motor SÍ está ingiriendo: si no, el motivo es «sin ingesta» y la fecha de la fuente puede ser vieja por eso.
				if ef.Estado == "ok" && now.Sub(*f.UltimaPublicacion) > fuenteSinPublicar {
					ef.Estado = "degradado"
					desde := f.UltimaPublicacion.Format(time.RFC3339)
					motivos = append(motivos, motivo{Componente: ef.Fuente, Codigo: "fuente_sin_publicar", Severidad: "degradado", Desde: &desde,
						Mensaje: fmt.Sprintf("La fuente no publica nada nuevo desde hace %d horas (publica una vez al día). El motor la sigue consultando y está al día: el retraso es de la fuente.",
							sp/3600)})
				}
			}
			global = peor(global, ef.Estado)
			fuentes = append(fuentes, ef)
		}
	}
	out["fuentes"] = fuentes
	out["motivos"] = motivos
	out["estado"] = global
	writeJSON(w, http.StatusOK, out)
}
