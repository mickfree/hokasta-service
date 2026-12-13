# Hokasta Service — Diseño v1 (MVP)

Middleware multi-proveedor de datos oficiales del Perú para los ERP de AllenFlow.
El ERP consume **capacidades de dominio** estables (`/v1/ruc`, `/v1/dni`, `/v1/tc/*`);
detrás, cada capacidad se resuelve con una **cadena de proveedores** intercambiables.
MVP: `sunat` (RUC/DNI/extras/TC) y `bcrp` (serie SBS de TC). Futuro: Decolecta, Facturalo,
OSCE, SUNARP, OSE, etc., sin cambiar el contrato del ERP.

> RENIEC queda fuera de alcance por decisión de producto (datos personales, costo por
> consulta y convenio). SUNAT por DNI solo devuelve vinculados con RUC.

## 1. Arquitectura

```
ERP AllenFlow (tenant A/B/…)
   │  HTTP + X-Tenant-Id (auditoría)
   ▼
┌──────────────────────────────────────────────────────────────┐
│ Binario Go (net/http + goquery + pgx) — serve | keys         │
│  services: cache-first + TTL + single-flight + stale-fallback│
│     │                        │                    │          │
│     ▼                        ▼                    ▼          │
│  BD central (Postgres)   Proveedores (adaptadores)        │
│  contribuyentes          ├─ SunatProveedor  (scraping)    │
│  tc_sunat / tc_sbs       ├─ BcrpProveedor   (API JSON)    │
│  consultas_log           └─ (futuro) Decolecta/Facturalo… │
└──────────────────────────────────────────────────────────────┘
```

- **Shared-nothing entre tenants, shared-caché de datos públicos**: la ficha RUC es
  información pública y se comparte; lo privado de cada cliente vive en su ERP.
- **Single-flight (MVP)**: lock en memoria por RUC; producción: lock Redis/DB.
- **Stale-fallback**: si todos los proveedores caen y hay cache, se devuelve el dato con
  `meta.stale=true` en vez de error — el ERP no se cae porque SUNAT está caído.

## 2. Proveedores (interfaz de extensión)

```go
type ProveedorContribuyente interface {
    Nombre() string
    ObtenerContribuyente(ctx, ruc) (*ProviderData, error)          // data_dominio + raw + proveedor
    BuscarPorDocumento(ctx, tipo, numero) (*ProviderData, error)
    ObtenerExtras(ctx, ruc, razonSocial) (*ProviderData, error)
}

type ProveedorTipoCambio interface {
    ObtenerTCSunatMes(ctx, anio, mes) (*ProviderData, error)       // solo SUNAT hoy
    ObtenerTCSBSRango(ctx, desde, hasta, moneda) (*ProviderData, error) // BCRP hoy
}
```

Reglas para todo proveedor futuro:
1. Devuelve el **modelo de dominio normalizado** + el `raw` original para auditoría.
2. Nunca lanza excepciones crudas hacia la API: usa `ProveedorError` /
   `ProveedorNoEncontrado`.
3. Se registra en `internal/providers/registry.go` y se activa por env
   (`PROVEEDORES_RUC=sunat,decolecta` = cadena con fallback).
4. Credenciales (API keys de proveedores pagos) solo por variables de entorno,
   jamás en la BD de dominio.

Capacidades y cadenas por defecto (env):

| Capacidad | Cadena MVP | Fuente |
|---|---|---|
| `contribuyente` + `documento` + `extras` | `sunat` | Scraping `cl-ti-itmrconsruc` (+ token falso 52 chars) |
| `tc_sunat` | `sunat` | JSON `cl-at-ittipcam/.../listarTipoCambio` (mes 0-based) |
| `tc_sbs` | `bcrp` | API JSON BCRPData series `PD04639PD/PD04640PD` |
| `dni` | `decolecta` (opcional, `PROVEEDORES_DNI=decolecta` + `DECOLECTA_TOKEN`) | API RENIEC de Decolecta (`api.decolecta.com/v1/reniec/dni`) |

## 3. Contrato de endpoints (v1)

Envelope común: `{"data": {...}, "meta": {...}}` ·
Error común: `{"error": {"codigo": "...", "mensaje": "..."}}`

### `GET /health` · `GET /v1/proveedores`
Salud y catálogo de proveedores/cadenas activas.

### `GET /v1/ruc/{ruc}` · `POST /v1/ruc/{ruc}/refresh`
Query: `refresh=true` fuerza reconsulta; `max_edad_horas` (def. `RUC_TTL_HORAS=24`).
Header opcional `X-Tenant-Id` para auditoría.

```json
{
  "data": {
    "ruc": "20413815071", "razon_social": "LO JUSTO S.A.C.",
    "tipo_contribuyente": "SOCIEDAD ANONIMA CERRADA", "tipo_documento": null,
    "estado": "ACTIVO", "condicion": "HABIDO",
    "domicilio_fiscal": "JR. HUANUCO NRO. 204 ... CERRO COLORADO",
    "direccion": "JR. HUANUCO NRO. 204 SEMI RURAL PACHACUTEC",
    "ubigeo": "040104", "ubigeo_codigo": "040104", "ubigeo_fuente": "padron",
    "departamento": "AREQUIPA", "provincia": "AREQUIPA", "distrito": "CERRO COLORADO",
    "es_agente_retencion": false, "es_agente_percepcion": false, "es_buen_contribuyente": false,
    "fecha_inscripcion": "2000-02-02", "fecha_inicio_actividades": "2000-02-02",
    "actividades_economicas": [
      {"tipo": "Principal", "codigo": "7120", "descripcion": "ENSAYOS Y ANÁLISIS TÉCNICOS"}],
    "comprobantes_electronicos": [{"tipo": "FACTURA", "desde": "30/11/2016"}],
    "padrones": ["NINGUNO"]
  },
  "meta": {"proveedor": "sunat", "fuente": "cache", "consultado_at": "2026-12-09T21:49:00Z",
           "stale": false, "edad_segundos": 3600}
}
```
Errores: `400 RUC_INVALIDO` (formato/dígito verificador, validado en local sin ir a SUNAT),
`404 NO_ENCONTRADO`, `502 PROVEEDOR_NO_DISPONIBLE` (solo si no hay cache stale).

### `GET /v1/dni/{dni}`
Compone SUNAT (`contribuyentes` vinculados: RUC, nombre, ubicación, estado) + RENIEC vía
proveedor `dni` (Decolecta si `PROVEEDORES_DNI=decolecta` y hay `DECOLECTA_TOKEN`):
`nombre_completo`, `nombres`, `apellido_paterno`, `apellido_materno` se agregan a `data`.
Los nombres de RENIEC se cachean en `dni_cache` por 180 días (el token solo vive en el
servidor). Si RENIEC no está configurado o falla, responde igual con lo de SUNAT y
`nombre_completo` = nombre del contribuyente vinculado (o `null`). `404 NO_ENCONTRADO`
solo si el DNI no existe en ninguna fuente.

### `GET /v1/ruc/{ruc}/full`
Ficha normal (misma lógica cache-first que `GET /v1/ruc/{ruc}`) más la sección
`establecimientos_anexos: {"establecimientos": [...]}` dentro de `data`. Es la versión
liviana para el ERP: solo 1 llamada extra a SUNAT (`getLocAnex`), contra las 10 de `/extras`.
Cada anexo agrega `direccion_corta`, `ubigeo`, `departamento`, `provincia` y `distrito`
(resueltos desde `padron_anexo` por similitud de dirección, o por parseo del domicilio).
Si la sección anexos falla, `data` igual responde con `"establecimientos": []` y un campo
`"error"` dentro de la sección. Los anexos parseados se persisten en `establecimientos_anexos`.

### `GET /v1/ruc/{ruc}/extras`
Los 10 `accion` de la ficha bajo demanda (11 requests a SUNAT en total): información
histórica, deuda coactiva, omisiones, trabajadores (12 períodos), actas probatorias,
facturas físicas, Reactiva Perú, garantía COVID-19, representantes legales y
establecimientos anexos. Las tres secciones tabulares se persisten en tablas hijas.

### `GET /v1/tc/sunat/{fecha}` · `GET /v1/tc/sbs/{fecha}` (USD)
```json
{"data": {"moneda": "USD", "fecha_solicitada": "2026-12-08", "fecha_valor": "2026-12-08",
          "compra": 3.467, "venta": 3.472, "fuente": "sunat", "es_ultimo_publicado": false},
 "meta": {...}}
```
Si la fecha no tiene publicación, se devuelve el último valor `<= fecha` con
`es_ultimo_publicado=true`. `POST /v1/tc/sunat/refresh?anio=&mes=` backfilla un mes.
Jobs diarios recomendados: TC SUNAT del mes corriente + rango SBS reciente en BCRP
(reintentar si BCRP aún marca `n.d.`).

## 4. Esquema de BD (resumen)

| Tabla | Clave | Contenido |
|---|---|---|
| `contribuyentes` | PK `ruc` | Ficha normalizada + listas JSON + derivados (`direccion`, `ubigeo*`, `departamento/provincia/distrito`, booleanos de régimen) + `raw_json`, `proveedor_origen`, `consultado_at` |
| `ubigeo` | PK `codigo` CHAR(6) | Catálogo INEI embebido en el binario (~1892 distritos), sembrado al boot |
| `padron_ruc` | PK `ruc` | Padrón reducido SUNAT (ubigeo y dirección descompuesta por RUC) |
| `padron_anexo` | — (índice ruc) | Padrón de locales anexos (ubigeo + dirección descompuesta, sin código de establecimiento) |
| `padron_regimen` | PK(ruc, regimen) | Agentes de retención/percepción y buenos contribuyentes (`desde`, `resolucion`) |
| `padron_meta` | PK `clave` | Fecha de la última carga exitosa por dataset |
| `dni_cache` | PK `dni` | Nombres RENIEC cacheados (TTL 180 días) por proveedor |
| `contribuyente_actividades` | UK(ruc,tipo,código) | CIIU principal/secundarias parseadas |
| `representantes_legales` | FK ruc | Documento, nombre, cargo, desde (se llena con extras) |
| `establecimientos_anexos` | FK ruc | Código, tipo, dirección (+ corta/ubigeo/dep/prov/dist enriquecidos) |
| `trabajadores_periodos` | UK(ruc,periodo) | Últimos 12 períodos PLAME (extras) |
| `tipos_cambio_sunat` | UK(fecha_publicacion,moneda) | Calendario SUNAT (compra/venta) |
| `tipos_cambio_sbs` | UK(fecha_cierre,moneda) | Cierre SBS vía BCRP (compra/venta) |
| `consultas_log` | PK id | Auditoría por tenant/proveedor/origen/resultado |

## 5. Políticas v1

- **TTL RUC**: 24 h por defecto; el ERP decide por caso (`max_edad_horas`). Snapshot en
  el ERP del cliente + `fecha_consulta` visible en pantalla.
- **Cache negativo**: no implementado en MVP (404 se devuelve y se loguea); fase 2 con TTL corto.
- **Ubigeo y dirección (orden de resolución)**: el ubigeo viene de `padron_ruc`; si el RUC
  no está en el padrón, del parseo de `domicilio_fiscal`
  (`<dir> <DEP> - <PROV> - <DIST>`, departamento por sufijo más largo contra el catálogo)
  → `ubigeo_fuente="domicilio"`; si no resuelve, `ubigeo=null`. La **`direccion` visible
  siempre sale del parseo de `domicilio_fiscal`** (formato ficha SUNAT, p. ej.
  `JR. HUANUCO NRO. 204 ...`, igual que `direccion_corta` en anexos); la dirección armada
  desde las columnas del padrón solo se usa como fallback cuando no hay ficha.
- **Booleanos de régimen**: primero `padron_regimen` (si hubo carga de agentes); si no,
  derivación del texto `padrones` de la ficha.
- **Padrones masivos**: `hokasta padron sync [--solo todo|padron|anexos|agentes]` (cron
  diario recomendado). Descarga streaming, `COPY` a tabla temporal y swap atómico:
  si falla a medias, la tabla vigente queda intacta. Última carga en `padron_meta`.
- **Validación local primero**: dígito verificador RUC y formato DNI antes de tocar red/BD.
- **Rate SUNAT**: el worker respeta 1–2 s entre requests por IP del servicio (centralizado).
- **Seguridad MVP**: API key `hk_...` por tenant con scopes (ver §6); `X-Tenant-Id`
  queda solo como auditoría cuando la key no se envía (modo dev).

## 6. API keys (estilo Decolecta: `hk_...`)

- Formato: `hk_` + 43 caracteres base64url de 32 bytes aleatorios (256 bits de entropía).
- En BD **solo vive el SHA-256** (`key_hash`) + un prefijo visible (`hk_xxxxxxxx`) para
  identificarla en listados. El secreto completo se muestra una sola vez al crearla.
- Consumo: `Authorization: Bearer hk_...` (o `X-API-Key: hk_...`).
- Scopes por key: `ruc:read`, `documento:read`, `tc:read` (o `*`).
- Ciclo de vida: `activo`, `revocado_at`, `expira_at`, `ultimo_uso_at`, `tenant_id`.

Gestión por CLI (sin exponer un endpoint admin en el MVP — el alta es un acto del operador):

```bash
# Desde el binario ya buildeado (no requiere tener el server corriendo; habla directo con la BD)
DATABASE_URL=postgres://hokasta:hokasta_dev@localhost:55433/hokasta_db \
  ./hokasta keys create --tenant allenflow-cliente-a --nombre "ERP Produccion" \
      --scope ruc:read,tc:read,documento:read --dias 365
./hokasta keys list --tenant allenflow-cliente-a
./hokasta keys revoke --prefix hk_ab12cd34
```

Activación en el server: `REQUIRE_API_KEY=true`.

## 7. Roadmap orientado a proveedores

1. **MVP actual**: SUNAT (RUC/DNI/extras/TC-SUNAT) + BCRP (TC-SBS).
2. **Quick wins sin scraping nuevo**: ubigeos (INEI), feriados, parámetros UIT/RMV,
   vencimientos SUNAT, indicadores BCRP adicionales.
3. **Derivados sobre la BD central**: validación por lote, watchlist/cambios, score de riesgo.
4. **Nuevos proveedores** (misma interfaz, solo se agregan adaptadores + env):
   pagos (Decolecta/Facturalo) como fallback de RUC/TC, OSCE-RNP, SUNARP, INDECOPI.
5. **Validación de CPE recibido** (spike pendiente): XML+CDR offline + API oficial con
   credenciales por tenant (vault cifrado, nunca Clave SOL).
