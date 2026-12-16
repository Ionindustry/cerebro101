package pg

import (
	"context"
	"testing"
	"time"

	"github.com/ionindustry/cerebro101/licitaciones/internal/connectors/fetch"
	"github.com/ionindustry/cerebro101/licitaciones/internal/ingest"
)

func TestSolicitudesDeIngestaSeAgrupanYSeVen(t *testing.T) {
	_, st := conectar(t)
	ctx := context.Background()
	antes := time.Now().Add(-time.Minute)
	if hay, err := st.IngestaSolicitadaDesde(ctx, antes); err != nil || hay {
		t.Fatalf("sin peticiones: hay=%v err=%v", hay, err)
	}
	nueva, err := st.SolicitarIngesta(ctx, "albert", time.Minute)
	if err != nil || !nueva {
		t.Fatalf("la primera petición se anota: nueva=%v err=%v", nueva, err)
	}
	if otra, err := st.SolicitarIngesta(ctx, "ana", time.Minute); err != nil || otra {
		t.Fatalf("una segunda a los pocos segundos no se anota: otra=%v err=%v", otra, err)
	}
	if hay, _ := st.IngestaSolicitadaDesde(ctx, antes); !hay {
		t.Fatal("la petición debe verse desde antes de hacerla")
	}
	if hay, _ := st.IngestaSolicitadaDesde(ctx, time.Now().Add(time.Minute)); hay {
		t.Fatal("no debe verse una petición posterior a «desde»")
	}
	if nueva, _ := st.SolicitarIngesta(ctx, "ana", 0); !nueva { // sin hueco mínimo siempre se anota
		t.Fatal("con hueco 0 se anota")
	}
}

func TestSolicitudesViejasSeBorran(t *testing.T) {
	pool, st := conectar(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO ingest_solicitudes (pedido_en, por) VALUES (now() - interval '8 days', 'vieja')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SolicitarIngesta(ctx, "hoy", time.Minute); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM ingest_solicitudes WHERE por = 'vieja'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("la de hace 8 días debe haberse borrado: n=%d err=%v", n, err)
	}
}

func TestMarcarAlDiaSeVeEnLasFuentes(t *testing.T) {
	_, st := conectar(t)
	ctx := context.Background()
	if err := st.SaveCheckpoint(ctx, "placsp-643", ingest.Checkpoint{LastRun: t0}); err != nil {
		t.Fatal(err)
	}
	fs, err := st.Fuentes(ctx)
	if err != nil || len(fs) != 1 || !fs[0].AlDia {
		t.Fatalf("lo que ya existía se da por al día: %+v err=%v", fs, err)
	}
	if err := st.MarcarAlDia(ctx, "placsp-643", false); err != nil {
		t.Fatal(err)
	}
	if fs, _ := st.Fuentes(ctx); fs[0].AlDia {
		t.Fatalf("debe verse que se está poniendo al día: %+v", fs)
	}
	if err := st.MarcarAlDia(ctx, "placsp-643", true); err != nil {
		t.Fatal(err)
	}
	if fs, _ := st.Fuentes(ctx); !fs[0].AlDia {
		t.Fatalf("debe volver a estar al día: %+v", fs)
	}
}

func TestFuentesDanLaFechaDePublicacionDeLaFuente(t *testing.T) {
	_, st := conectar(t)
	ctx := context.Background()
	cp := ingest.Checkpoint{LastRun: t0, Validators: fetch.Validators{ETag: `"x"`, LastModified: "Mon, 14 Dec 2026 19:18:32 GMT"}}
	if err := st.SaveCheckpoint(ctx, "placsp-643", cp); err != nil {
		t.Fatal(err)
	}
	fs, err := st.Fuentes(ctx)
	want := time.Date(2026, 12, 14, 19, 18, 32, 0, time.UTC)
	if err != nil || len(fs) != 1 || fs[0].UltimaPublicacion == nil || !fs[0].UltimaPublicacion.Equal(want) || fs[0].Expediente != 0 {
		t.Fatalf("debe leer el Last-Modified de la fuente: %+v err=%v", fs, err)
	}
	cp.Validators.LastModified = "no es una fecha"
	if err := st.SaveCheckpoint(ctx, "placsp-643", cp); err != nil {
		t.Fatal(err)
	}
	if fs, _ := st.Fuentes(ctx); fs[0].UltimaPublicacion != nil {
		t.Fatalf("una fecha que no se entiende se ignora: %+v", fs[0])
	}
}
