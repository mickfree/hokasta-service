# Hokasta Service — Datos oficiales PE

Middleware multi-proveedor en **Go** para los ERP de AllenFlow.
**MVP: SUNAT + BCRP.** Diseño completo (contrato de endpoints, esquema de BD,
políticas de cache y guía para sumar proveedores): [`docs/DISENO_V1.md`](docs/DISENO_V1.md).

> La versión prototipo en Python quedó respaldada en
> `../hokasta-service-python-backup-2026-12-13.zip` (misma carpeta `dev-projects`).

## Endpoints disponibles

Base: `http://localhost:8010` · Respuestas: `{"data": {...}, "meta": {...}}` ·
Errores: `{"error": {"codigo": "...", "mensaje": "..."}}`
(`400` validación · `401` API key requerida/inválida · `403` sin permiso ·
`404` no encontrado · `502` proveedor no disponible y sin cache)

| Método y ruta | Descripción |
|---|---|
| `GET /health` | Estado del servicio (sin auth) |
| `GET /v1/proveedores` | Proveedores registrados y cadenas activas por capacidad |
| `GET /v1/ruc/{ruc}` | Ficha RUC cache-first (Postgres → SUNAT si falta/venció), con `direccion`, `ubigeo` INEI, `departamento/provincia/distrito`, `ubigeo_fuente` y `es_agente_retencion/percepcion`, `es_buen_contribuyente`. Query: `refresh=true`, `max_edad_horas=N` |
| `POST /v1/ruc/{ruc}/refresh` | Fuerza reconsulta al proveedor y actualiza la BD |
| `GET /v1/ruc/{ruc}/full` | Ficha normal + `establecimientos_anexos` con `direccion_corta` y ubigeo por anexo (versión liviana de extras: 1 llamada extra a SUNAT) |
| `GET /v1/ruc/{ruc}/extras` | Los 10 extras de la ficha bajo demanda: info. histórica, deuda coactiva, omisiones, trabajadores (12 períodos), actas probatorias, facturas físicas, Reactiva Perú, garantía COVID-19, representantes legales y establecimientos anexos |
| `GET /v1/dni/{dni}` | RUCs vinculados en SUNAT + nombres RENIEC (`nombre_completo`, `nombres`, apellidos) vía proveedor Decolecta si está configurado (`PROVEEDORES_DNI=decolecta` + `DECOLECTA_TOKEN`); sin RENIEC, `nombre_completo` sale del contribuyente vinculado |
| `GET /v1/tc/sunat/{fecha}` | Tipo de cambio USD SUNAT (compra/venta) publicado en esa fecha (`YYYY-MM-DD`) |
| `GET /v1/tc/sbs/{fecha}` | Tipo de cambio USD SBS — promedio ponderado, cierre de esa fecha (vía API BCRP) |
| `POST /v1/tc/sunat/refresh?anio=2026&mes=12` | Backfill del mes SUNAT completo a la BD (`mes` 1–12) |

`meta` incluye: `proveedor`, `fuente` (`cache` | `proveedor:sunat` | `proveedor:bcrp`),
`consultado_at`, `stale` (true si responde de cache vencida porque el proveedor falló) y
`edad_segundos`. Scopes de API key por endpoint: `ruc:read`, `documento:read`, `tc:read`.

```bash
curl http://localhost:8010/v1/ruc/20413815071
curl http://localhost:8010/v1/ruc/20413815071/full
curl "http://localhost:8010/v1/ruc/20413815071?max_edad_horas=720"
curl -X POST http://localhost:8010/v1/ruc/20413815071/refresh
curl http://localhost:8010/v1/dni/29641751
curl http://localhost:8010/v1/tc/sunat/2026-12-08
curl http://localhost:8010/v1/tc/sbs/2026-12-04
```

## Padrones masivos (ubigeo + regímenes) — cron diario

Alimenta `padron_ruc` (ubigeo por RUC), `padron_anexo` (ubigeo de locales) y
`padron_regimen` (agentes de retención/percepción + buenos contribuyentes).
Descarga streaming + `COPY` a tabla temporal con swap atómico: si falla, la
tabla vigente no se pierde.

```bash
DATABASE_URL=postgres://hokasta:hokasta_dev@localhost:55433/hokasta_db \
  ./hokasta padron sync                       # todo: padrón + anexos + agentes
./hokasta padron sync --solo=agentes          # solo regímenes
docker compose exec api /hokasta padron sync  # dentro del contenedor
```

El ubigeo se resuelve primero desde el padrón (`ubigeo_fuente="padron"`) y, si el
RUC no está, parseando el domicilio fiscal contra el catálogo INEI embebido
(`ubigeo_fuente="domicilio"`).

## API keys (`hk_...`, estilo Decolecta) — desde el binario ya buildeado

No se necesita tener el servidor corriendo: el mismo ejecutable genera las keys contra la BD.

```bash
# Build local (una vez)
go build -o hokasta ./cmd/hokasta

# Crear (el secreto se muestra UNA vez; en BD solo va su SHA-256)
DATABASE_URL=postgres://hokasta:hokasta_dev@localhost:55433/hokasta_db \
  ./hokasta keys create --tenant allenflow-cliente-a --nombre "ERP Produccion" \
      --scope ruc:read,tc:read,documento:read --dias 365

./hokasta keys list --tenant allenflow-cliente-a
./hokasta keys revoke --prefix hk_ab12cd34

# Consumo (con REQUIRE_API_KEY=true en el server)
curl -H "Authorization: Bearer hk_..." http://localhost:8010/v1/ruc/20413815071
```

## Arranque rápido (Docker)

```bash
docker compose up --build
curl http://localhost:8010/health
curl http://localhost:8010/v1/ruc/20413815071

# Keys dentro del contenedor (Postgres vía servicio db, sin exponer credenciales)
docker compose exec api /hokasta keys create --tenant allenflow-cliente-a \
    --nombre "ERP Produccion" --scope ruc:read,tc:read,documento:read --dias 365
```

> Nota de despliegue: en Docker Desktop (Windows), SUNAT/Cloudflare puede devolver
> `403` a la llamada de red desde dentro del contenedor aunque el mismo binario en el
> host sí funcione (verificado). En ese caso el servicio responde desde cache
> (`meta.stale=true`). Antes de producción, probar el egress del servidor destino
> (VPS/proxy) contra `GET /v1/ruc/{ruc}`.

## Arranque local sin Docker

Requiere un Postgres accesible vía `DATABASE_URL`:

```bash
go build -o hokasta ./cmd/hokasta
export DATABASE_URL=postgres://hokasta:hokasta_dev@localhost:55433/hokasta_db
# Opcional — RENIEC para /v1/dni (el token solo vive en este proceso):
# export PROVEEDORES_DNI=decolecta DECOLECTA_TOKEN=...
./hokasta serve --addr :8010
```

## Sumar un proveedor nuevo (ej. Decolecta)

1. Crea `internal/providers/decolecta.go` implementando `ProveedorContribuyente`
   y/o `ProveedorTipoCambio` (devolver modelo de dominio + `raw`).
2. Regístralo en `internal/providers/registry.go`.
3. Actívalo por env: `PROVEEDORES_RUC=sunat,decolecta` (cadena con fallback).

El ERP no cambia: sigue consumiendo `/v1/...`.
