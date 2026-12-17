# Registro de cambios de github.com/athendat/pagath-sdk-go (Go)

Versiones publicadas en el espejo `athendat/pagath-sdk-go` y proxy.golang.org, de la más reciente a la más antigua. El formato sigue [Keep a Changelog](https://keepachangelog.com/es-ES/1.1.0/) y el versionado, SemVer. Las fechas son las de publicación en el registro (UTC). Las versiones de Go llevan el prefijo `v` en el módulo (`v1.0.1`) y el tag `sdk-go-v<versión>` en este repositorio.

El registro de cambios del portal ([docs.pagath.cu](https://docs.pagath.cu)) recoge también los de la API y los webhooks. Las versiones anteriores al traslado de este SDK a `pagath-sdks` se publicaron desde `athendat/pagath-core`, donde se conservan sus tags `sdk-*`.

## 1.0.2 - 2026-12-17

- Sin cambios en la API. Primera versión publicada desde athendat/pagath-sdks (ADR-0064 de pagath-core).

## 1.0.1 - 2026-12-16

### Corregido

- Con un `504` a un POST, o con el `503 service_unavailable` de una devolución, `Error.Status` lleva el estado HTTP (504 o 503) y el error sigue con código `outcome_unknown`. Antes quedaba en 0, igual que un corte de red, que sigue en 0.
- La API del SDK no cambia respecto a 1.0.0.
- Compatible con API v1 y webhooks v1.

## 1.0.0 - 2026-12-14

- Primera versión estable de `github.com/athendat/pagath-sdk-go`. Desde esta versión rige SemVer estricto: un cambio incompatible exigirá la ruta `github.com/athendat/pagath-sdk-go/v2`.
- La API del SDK no cambia respecto a 0.2.0.
- Cambio de comportamiento: un 5xx del servidor de autorización (una caída o un 522 de Cloudflare) llega como `ErrTransport`, no como `ErrAuthentication`. `ErrAuthentication` queda para las credenciales o el token rechazados (pagath-core#423).
- `CreateOrderRequest.Reference` documenta que admite hasta 20 caracteres.
- Compatible con API v1 y webhooks v1.

## 0.2.0 - 2026-12-14

- Cambio de contrato (webhook único, ADR-0062 de `pagath-core`), publicado como excepción a SemVer mientras el SDK está en 0.x: `CreateOrderRequest.WebhookURL` opcional (la URL del webhook de esa orden; el SDK no la valida y, si está vacía, no se envía) sustituye al selector de webhook por orden. `Order.WebhookURL` sustituye a ese selector y `PaymentEventData` ya no lo tiene.
- **Aviso de ruptura:** `AvailableGateway.Currency` se retira, publicado como excepción a SemVer mientras el SDK está en 0.x (ADR-0063 de `pagath-core`). Sustitúyelo por `AvailableGateway.Currencies`, una lista de monedas de la pasarela. Quien leía `Currency` debe elegir una moneda de la lista.
- `CreateOrderRequest.Currency` es opcional: se envía solo si se indica. El SDK no valida ni normaliza la moneda.
- Los `422` con `currency_required` o `currency_not_available` llegan como `ErrValidation`, con su código en `Problem.Code`. Otro `422` no específico sigue como `ErrAPIError`.
- Compatible con API v1 y webhooks v1.

## 0.1.0 - 2026-12-12

- Primera versión de `github.com/athendat/pagath-sdk-go`, publicada desde el repositorio espejo de solo lectura. Es una versión 0.x: la API del SDK puede cambiar entre versiones menores.
- Órdenes de pago, devoluciones, pasarelas disponibles, token OAuth renovado automáticamente y verificación de webhooks, compatible con API v1 y webhooks v1.
