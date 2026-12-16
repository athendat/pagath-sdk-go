# Pagath SDK para Go

[![Go Reference](https://pkg.go.dev/badge/github.com/athendat/pagath-sdk-go.svg)](https://pkg.go.dev/github.com/athendat/pagath-sdk-go)
[![Licencia: MIT](https://img.shields.io/badge/licencia-MIT-blue.svg)](https://opensource.org/license/mit)
[![Go](https://img.shields.io/badge/go-%E2%89%A5%201.26-00ADD8.svg)](https://go.dev)

Cliente de servidor para la API de pagos de Pagath: crea órdenes de pago y devoluciones, consulta su estado y verifica la firma de los webhooks. Obtiene y renueva el token OAuth por ti. Funciona solo en servidores: guarda tus credenciales.

`Client` y `WebhookVerifier` son seguros entre goroutines: créalos una sola vez por proceso y compártelos. Toda operación recibe un `context.Context`, que es la única forma de cancelarla o ponerle un plazo.

## Instalación

```sh
go get github.com/athendat/pagath-sdk-go@v1.0.1
```

```go
import pagath "github.com/athendat/pagath-sdk-go"
```

Este repositorio es un espejo de solo publicación: el código se desarrolla en el monorepo de Pagath y cada versión llega aquí como un único commit. No se aceptan PR ni issues en este repositorio.

## Inicio rápido

Pide las credenciales de sandbox de tu aplicación conectada y guárdalas en variables de entorno (`PAGATH_CLIENT_ID`, `PAGATH_CLIENT_SECRET`). Nunca las escribas en el código. Este ejemplo recorre el flujo completo: elige una pasarela, crea una orden y consulta su estado.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	pagath "github.com/athendat/pagath-sdk-go"
)

func main() {
	ctx := context.Background()

	client, err := pagath.NewClient(pagath.Config{
		Environment:  pagath.Sandbox,
		ClientID:     os.Getenv("PAGATH_CLIENT_ID"),
		ClientSecret: os.Getenv("PAGATH_CLIENT_SECRET"),
	})
	if err != nil {
		log.Fatal(err)
	}

	// 1. Consulta las pasarelas disponibles y lee los datos que exige la elegida.
	gateways, err := client.Gateways.List(ctx)
	if err != nil {
		log.Fatal(err)
	}
	var gateway *pagath.AvailableGateway
	for i := range gateways {
		if gateways[i].Gateway == "transfermovil" {
			gateway = &gateways[i]
		}
	}
	if gateway == nil {
		log.Fatal("Tu aplicación no tiene Transfermóvil disponible.")
	}
	fmt.Println(gateway.GatewayData) // p. ej. [{phone phone true}]

	// 2. Guarda tu número de orden antes de enviar. Importe mínimo en sandbox: 1.00.
	const reference = "ORD-184"
	request := pagath.CreateOrderRequest{
		Gateway:    gateway.Gateway,
		Reference:  reference,
		Amount:     pagath.MustParseAmount("1.00"),
		// Opcional: webhook propio de esta orden en lugar del de la aplicación. Vacío, no se envía.
		// El SDK no la valida; Pagath la rechaza con un error de validación si no es válida.
		WebhookURL: "https://tienda.example/pagath/webhook",
	}
	if len(gateway.GatewayData) > 0 { // Envía GatewayData solo si la pasarela lo declara.
		request.GatewayData = map[string]string{"phone": os.Getenv("PAGATH_PHONE")}
	}
	created, err := client.Orders.Create(ctx, request)
	if err != nil {
		log.Fatal(err)
	}

	// 3. Presenta el enlace o el código QR al pagador.
	order := created.Resource
	fmt.Println(created.Outcome, order.ID, order.Link, order.QRCode)

	// 4. Consulta el estado por id o por número de orden.
	byID, err := client.Orders.Get(ctx, order.ID)
	if err != nil {
		log.Fatal(err)
	}
	byReference, err := client.Orders.GetByReference(ctx, reference)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(byID.PaymentStatus, byReference.PaymentStatus)
}
```

El sandbox de Transfermóvil cobra de verdad: por eso el ejemplo usa el importe mínimo, 1.00.

> **Solo `PaymentStatus == pagath.PaymentStatusPaid` confirma el cobro.** Ni el resultado `Created` de la creación ni el regreso del pagador a tu sitio demuestran que se cobró. Entrega el producto únicamente cuando la orden esté en `paid`.

`Orders.Complete` y `Orders.Cancel` reciben el id de la orden. `Complete` solo se usa con las pasarelas cuya capacidad `Capabilities.RequiresCompletion` es `true`.

## Resultados y `Outcome`

Las operaciones que cambian estado (`Orders.Create`, `Orders.Complete`, `Orders.Cancel`, `Refunds.Create`) devuelven un `*pagath.Result[T]` con tres campos: `Outcome`, `Resource` y `Location`. El `Outcome` sale del estado HTTP:

| `Outcome` | Estado HTTP | Significado |
| --- | --- | --- |
| `pagath.Created` | 201 | Pagath ejecutó la operación ahora. |
| `pagath.Existing` | 200 | Una solicitud equivalente anterior ya se había ejecutado: `Resource` es ese recurso. |
| `pagath.Accepted` | 202 | Pagath aceptó la operación, pero no la ha terminado. No es un error: consulta el recurso hasta que se asiente. |

Las consultas (`Get`, `GetByReference`, `Gateways.List`) devuelven el recurso directamente.

## Monedas

Si la aplicación tiene cuentas en varias monedas en una pasarela, elige la moneda de cada orden. `gateway.Currencies` lista las monedas disponibles de cada pasarela; envía una de ellas como `Currency` en `CreateOrderRequest`. Si la dejas vacía, el SDK no la envía, y Pagath responde `422 currency_required` cuando hace falta indicarla. El SDK no valida ni normaliza la moneda.

```go
request := pagath.CreateOrderRequest{
	Gateway:   "transfermovil",
	Reference: "ORD-186",
	Amount:    pagath.MustParseAmount("5.00"),
	Currency:  "USD", // Una de gateway.Currencies.
}
```

> **Cambio en 0.2.0:** `AvailableGateway.Currency` se retira y se sustituye por `AvailableGateway.Currencies`, una lista. Ver las notas de versión.

## Recibir webhooks

Pagath envía un webhook a tu servidor cuando cambia el estado de un pago o de una devolución. Verifica la firma sobre el cuerpo en crudo, sin interpretarlo antes. Crea el verificador con el secreto de firma del destino (`whsec_...`), que no es tu credencial de acceso. Es independiente de `Client` y seguro entre goroutines.

```go
package main

import (
	"errors"
	"io"
	"log"
	"net/http"
	"os"

	pagath "github.com/athendat/pagath-sdk-go"
)

func main() {
	verifier, err := pagath.NewWebhookVerifier(os.Getenv("PAGATH_WEBHOOK_SECRET"))
	if err != nil {
		log.Fatal(err)
	}

	http.HandleFunc("POST /webhooks/pagath", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body) // Los bytes originales son lo que se firma.
		if err != nil {
			http.Error(w, "", http.StatusBadRequest)
			return
		}
		event, err := verifier.Verify(body, r.Header)
		if err != nil {
			if errors.Is(err, pagath.ErrWebhookVerification) || errors.Is(err, pagath.ErrUnsupportedSchemaVersion) {
				http.Error(w, "", http.StatusBadRequest) // Firma inválida o cuerpo mal formado: no lo proceses.
				return
			}
			http.Error(w, "", http.StatusInternalServerError)
			return
		}

		// Deduplica por event.Envelope().EventID: las entregas pueden repetirse.
		switch e := event.(type) {
		case *pagath.PaymentEvent:
			log.Println("Pago", e.Data.Reference, e.Data.PaymentStatus)
		case *pagath.RefundEvent:
			log.Println("Devolución", e.Data.RefundID, e.Data.RefundStatus)
		case *pagath.UnknownEvent:
			log.Println("Tipo que este SDK no conoce:", e.Envelope().EventType, string(e.Data))
		}
		w.WriteHeader(http.StatusNoContent) // Responde 2xx solo después de guardar el evento.
	})

	log.Fatal(http.ListenAndServe(":8080", nil))
}
```

- Responde `2xx` solo después de guardar el webhook. Las entregas pueden repetirse y llegar fuera de orden: deduplica por `EventID` y consulta la orden para conocer su estado vigente.
- `WebhookEvent` es una interfaz cerrada: solo `*PaymentEvent`, `*RefundEvent` y `*UnknownEvent`. Un `*UnknownEvent` es un tipo nuevo para esta versión del SDK: confirma con `2xx` y conserva `Data`, que llega sin interpretar, y `RawBody`, el cuerpo exacto que envió Pagath.
- `ErrUnsupportedSchemaVersion` indica un `schemaVersion` distinto de `v1`. Cualquier otro fallo de verificación es `ErrWebhookVerification`.
- La firma admite una marca de tiempo a 300 segundos como máximo del reloj actual.

## Errores e idempotencia

Todo error que devuelve el SDK es un `*pagath.Error`. Comprueba la clase con `errors.Is` y los centinelas (`ErrNotFound`, `ErrTransport`...), y lee los detalles (`Status`, `Problem`, `Recovery`) con `errors.As`.

| Centinela | Cuándo ocurre | Qué hacer |
| --- | --- | --- |
| `ErrValidation` | La solicitud es inválida (422), también por moneda (`currency_required`, `currency_not_available`). | Corrige la solicitud con `Problem.Errors`. |
| `ErrAuthentication`, `ErrForbidden` | Credenciales o token rechazados (401), o permiso insuficiente (403). | Revisa credenciales y `Scopes`. |
| `ErrNotFound` | El recurso no existe (404). | Revisa el id o el número de orden. |
| `ErrConflict` | La solicitud choca con el estado del recurso (409). | Consulta el recurso antes de decidir. |
| `ErrOperationNotSupported`, `ErrGatewayRejected` | La pasarela no admite la operación o la rechazó. | Lee `Problem.Code` y `Problem.Detail`. |
| `ErrReservationCleanupPending` | Pagath no pudo confirmar que liberó el registro (503). | Consulta y repite con la misma identidad. |
| `ErrAPIError` | Cualquier otro error de la API. | Usa `Status` y `Problem`. |
| `ErrTransport` | Una consulta no se completó o no se obtuvo el token, también cuando el servidor de autorización falla con un 5xx. | Reintenta: no cambió nada en Pagath. |
| `ErrOutcomeUnknown` | Un POST se envió y Pagath no confirmó el resultado: corte de red, `504`, o `503 service_unavailable` al crear una devolución. Pagath pudo ejecutarlo. `Status` distingue los casos: 0 sin respuesta, 504 o 503. | Consulta antes de repetir. |
| `ErrUnreadableResource` | Pagath respondió 2xx, pero el recurso no se puede leer. | La operación se ejecutó: consúltala, no repitas el POST. |
| `ErrUnsupportedAPIVersion` | Pagath respondió con una versión de API que el SDK no admite. | Actualiza el SDK. Tras un POST, consulta antes de repetir. |
| `ErrCancelled` | Tu `context` se canceló o venció su plazo. También coincide con `context.Canceled` o `context.DeadlineExceeded`. | Si era un POST, consulta antes de repetir. |
| `ErrInvalidArgument` | Un argumento o la configuración se rechazó antes de enviar nada. | Corrige la llamada. |

Un error en un POST no siempre significa que la operación no ocurrió. Con `outcome_unknown`, `Error.Recovery` dice cómo encontrar el recurso: consulta por tu número de orden antes de repetir.

```go
const reference = "ORD-185" // Guárdalo antes de enviar.
_, err := client.Orders.Create(ctx, pagath.CreateOrderRequest{
	Gateway:     "transfermovil",
	Reference:   reference,
	Amount:      pagath.MustParseAmount("1.00"),
	GatewayData: map[string]string{"phone": os.Getenv("PAGATH_PHONE")},
})

var failure *pagath.Error
switch {
case err == nil:
	// Creada.
case errors.As(err, &failure) && failure.Code == pagath.CodeOutcomeUnknown:
	// Pagath pudo crear la orden: consúltala antes de crear otra.
	order, getErr := client.Orders.GetByReference(ctx, failure.Recovery.Reference)
	if getErr != nil {
		return getErr
	}
	fmt.Println(order.CreationStatus, order.PaymentStatus)
case errors.Is(err, pagath.ErrValidation):
	errors.As(err, &failure)
	for _, field := range failure.Problem.Errors {
		fmt.Println(field.Pointer, field.Detail)
	}
default:
	return err
}
```

Para `Complete` y `Cancel`, `Recovery.ResourceID` trae el id de la orden y se consulta con `Orders.Get`.

## Devoluciones

Una devolución exige una clave de idempotencia: guárdala antes de enviar y reutilízala, con el mismo contenido, en cada reintento. Lo mejor es usar el identificador de la devolución en tu sistema; `NewIdempotencyKey()` genera un UUID v4 cuando no tienes uno. El SDK nunca genera ni guarda una clave por ti. La clave admite de 1 a 255 caracteres de `A-Za-z0-9._:-`. Pide los permisos `refunds:read` y `refunds:write` en `Scopes`.

```go
client, err := pagath.NewClient(pagath.Config{
	Environment:  pagath.Sandbox,
	ClientID:     os.Getenv("PAGATH_CLIENT_ID"),
	ClientSecret: os.Getenv("PAGATH_CLIENT_SECRET"),
	Scopes:       []string{"payments:read", "refunds:read", "refunds:write"},
})
if err != nil {
	return err
}

idempotencyKey := "refund-ORD-184-1" // O pagath.NewIdempotencyKey(); guárdala antes de enviar.
refund, err := client.Refunds.Create(ctx, pagath.CreateRefundRequest{
	Reference:   "ORD-184", // Número de orden de la orden pagada.
	Amount:      pagath.MustParseAmount("0.50"),
	Description: "Devolución parcial",
}, idempotencyKey)
if err != nil {
	return err
}

status, err := client.Refunds.Get(ctx, refund.Resource.ID)
if err != nil {
	return err
}
fmt.Println(status.RefundStatus)
```

Si el resultado es incierto (`ErrOutcomeUnknown`), consulta la devolución o repite la llamada solo con la misma clave y el mismo contenido: `Error.Recovery` trae el número de orden y la clave.

## Importes: `Amount`

`Amount` es un importe decimal exacto y no negativo, respaldado por su texto. Se serializa como un número JSON con ese mismo texto, así que no hay redondeo de coma flotante. No tiene aritmética: convierte `String()` a tu librería decimal si necesitas calcular. El valor cero es un importe sin definir, y Pagath lo rechaza.

```go
amount, err := pagath.ParseAmount("10.50") // Rechaza negativos, exponentes y ceros a la izquierda.
if err != nil {
	return err
}
literal := pagath.MustParseAmount("10.50") // Entra en pánico si el texto no es válido: para literales.
fromCents := pagath.AmountFromMinorUnits(1050, 2) // 10.50

fmt.Println(amount, literal.Equal(fromCents)) // 10.50 true
```

## Configuración

```go
client, err := pagath.NewClient(pagath.Config{
	Environment:        pagath.CustomEnvironment("https://api.ejemplo.test", "https://auth.ejemplo.test"),
	ClientID:           os.Getenv("PAGATH_CLIENT_ID"),
	ClientSecret:       os.Getenv("PAGATH_CLIENT_SECRET"),
	Scopes:             []string{"payments:read", "payments:write"},
	HTTPClient:         &http.Client{Timeout: 10 * time.Second},
	TokenRenewalMargin: 10 * time.Second,
})
```

- `Environment`: `pagath.Production`, `pagath.Sandbox` o `pagath.CustomEnvironment(apiURL, authURL)`. Es obligatorio.
- `Scopes`: los permisos que pide el token. Para consultar y cobrar necesitas `payments:read` y `payments:write`. Vacío pide los de la aplicación.
- `HTTPClient`: envía todas las solicitudes; por defecto `http.DefaultClient`. Su `Timeout` se aplica a cada solicitud, y su `Transport` sirve para un proxy o para pruebas.
- `TokenProvider`: sustituye la gestión del token por la tuya; con él no pasas `ClientID` ni `ClientSecret`.
- `TokenRenewalMargin`: cuánto antes de caducar renueva el SDK su token. Por defecto 30 s.
- `TokenStore`: comparte el token entre réplicas, por ejemplo en Redis.

Una configuración inválida devuelve un `*pagath.Error` con código `invalid_argument` (`errors.Is(err, pagath.ErrInvalidArgument)`); `NewClient` nunca entra en pánico. El cliente guarda secretos: créalo solo en el servidor.

Las tres opciones del token se explican en [Gestión del token](#gestión-del-token).

## Gestión del token

El SDK pide el token con `client_credentials` cuando lo necesita, lo guarda en memoria y lo renueva antes de que caduque. Si Pagath rechaza un token con `401`, lo descarta, pide otro y repite la llamada una vez. Tres campos de `Config` ajustan este comportamiento: `TokenRenewalMargin`, `TokenStore` y `TokenProvider`. `client.Auth.RevokeToken(ctx)` revoca el token actual y lo descarta; la siguiente llamada obtiene otro.

### Margen de renovación

`TokenRenewalMargin` fija cuánto antes de caducar renueva el SDK su token. Por defecto son 30 segundos.

```go
client, err := pagath.NewClient(pagath.Config{
	Environment:        pagath.Production,
	ClientID:           os.Getenv("PAGATH_CLIENT_ID"),
	ClientSecret:       os.Getenv("PAGATH_CLIENT_SECRET"),
	TokenRenewalMargin: 10 * time.Second,
})
```

- Un valor negativo es un error de configuración; cero significa el valor por defecto.
- Si el token vive menos del doble del margen, el SDK lo renueva a la mitad de su vida: el margen real es el menor entre el configurado y la mitad de la vida del token.
- No se combina con `TokenProvider`: con un proveedor, el SDK no renueva el token. Con un almacén sí es válido.

### Almacén de tokens

Con varias réplicas, cada una pide su propio token. Un `TokenStore` las hace compartir uno, por ejemplo en Redis. El SDK sigue obteniendo el token, aplicando el margen y reintentando tras un `401`; el almacén solo lo guarda. Su contrato es:

- `Load(ctx)` devuelve el token guardado y `found`, que es `false` si no hay ninguno.
- `Save(ctx, token)` guarda el `pagath.AccessToken{Value, ExpiresAt}` que el SDK acaba de obtener. `ExpiresAt` es el instante en que el token caduca, no el momento en que el SDK lo renueva.
- `Delete(ctx, token)` es de comparar y borrar: elimina el token guardado solo si su valor sigue siendo `token`. Así no borra uno más nuevo que otra réplica guardó mientras tanto.

En cada llamada, el SDK sigue estos pasos:

1. Si el token en memoria está fuera del margen, lo usa.
2. Si no, llama a `Load`; si el token del almacén es válido, lo copia a memoria y lo usa.
3. Si tampoco sirve, renueva con OAuth, llama a `Save` y lo usa.
4. Tras un `401`, llama a `Delete` con el token rechazado y vuelve al paso 2 una sola vez. Un token igual al rechazado no se reutiliza.

Este ejemplo guarda el token en Redis con `github.com/redis/go-redis/v9`. Esa dependencia es de tu aplicación: el módulo del SDK no la incluye. El token se guarda tal cual, con una expiración igual a `ExpiresAt`, para que el script Lua compare el valor completo.

```go
package pagathstore

import (
	"context"
	"errors"
	"log/slog"
	"time"

	pagath "github.com/athendat/pagath-sdk-go"
	"github.com/redis/go-redis/v9"
)

const key = "pagath:access-token"

// Comparar y borrar: solo borra si el valor guardado sigue siendo el rechazado.
var deleteScript = redis.NewScript(
	`if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) else return 0 end`)

// RedisTokenStore implementa pagath.TokenStore sobre Redis.
type RedisTokenStore struct {
	Redis  redis.Cmdable
	Logger *slog.Logger
}

func (s RedisTokenStore) Load(ctx context.Context) (pagath.AccessToken, bool, error) {
	pipe := s.Redis.TxPipeline()
	value := pipe.Get(ctx, key)
	remaining := pipe.PTTL(ctx, key)
	if _, err := pipe.Exec(ctx); err != nil {
		if !errors.Is(err, redis.Nil) { // redis.Nil: no hay token guardado.
			s.Logger.Warn("No se pudo leer el token de Pagath de Redis.", "error", err)
		}
		return pagath.AccessToken{}, false, nil
	}
	if remaining.Val() <= 0 {
		return pagath.AccessToken{}, false, nil
	}
	return pagath.AccessToken{Value: value.Val(), ExpiresAt: time.Now().Add(remaining.Val())}, true, nil
}

func (s RedisTokenStore) Save(ctx context.Context, token pagath.AccessToken) error {
	lifetime := time.Until(token.ExpiresAt)
	if lifetime <= 0 {
		return nil
	}
	if err := s.Redis.Set(ctx, key, token.Value, lifetime).Err(); err != nil {
		s.Logger.Warn("No se pudo guardar el token de Pagath en Redis.", "error", err)
	}
	return nil
}

func (s RedisTokenStore) Delete(ctx context.Context, token string) error {
	if err := deleteScript.Run(ctx, s.Redis, []string{key}, token).Err(); err != nil {
		s.Logger.Warn("No se pudo borrar el token de Pagath de Redis.", "error", err)
	}
	return nil
}
```

Pásalo al cliente con las credenciales:

```go
rdb := redis.NewClient(&redis.Options{Addr: os.Getenv("REDIS_ADDR")})

client, err := pagath.NewClient(pagath.Config{
	Environment:  pagath.Production,
	ClientID:     os.Getenv("PAGATH_CLIENT_ID"),
	ClientSecret: os.Getenv("PAGATH_CLIENT_SECRET"),
	TokenStore:   pagathstore.RedisTokenStore{Redis: rdb, Logger: slog.Default()},
})
```

- **Registra los fallos dentro de tu almacén.** Un fallo de `Load`, `Save` o `Delete` nunca hace fallar la llamada: el SDK ignora el error y sigue con el token en memoria y con OAuth. Si no lo registras tú, nadie lo verá. Devolver el error o no da igual.
- **Las réplicas pueden renovar a la vez.** No hay bloqueo distribuido: dos réplicas pueden pedir un token al mismo tiempo y las dos lo guardan; gana el último `Save`. Pagath emite tokens independientes, así que el coste es un token más.
- Los tres métodos deben ser seguros entre goroutines.

### Proveedor de tokens

Si tu aplicación no tiene el `ClientSecret`, o ya obtienes los tokens por tu cuenta, pasa un `TokenProvider`. El SDK le pide el token en cada llamada y no lo renueva ni lo guarda. Úsalo para:

- **Un servicio central de tokens** de tu organización, que los obtiene una vez para todas las aplicaciones.
- **Un Vault con el token ya emitido**: otro proceso lo emite y lo deja en Vault.
- **Pruebas** que inyectan un token fijo.

El contrato son dos métodos: `Token(ctx)` devuelve un token válido, e `InvalidateToken(ctx, token)` se llama con el token que Pagath rechazó (`401`) justo antes de pedir otro con `Token` y repetir la llamada una vez. Ambos deben ser seguros entre goroutines. Este proveedor lee el token ya emitido de un Vault (motor KV v2) y lo descarta cuando se lo rechazan:

```go
type vaultTokenProvider struct {
	mu     sync.Mutex
	cached string
}

func (p *vaultTokenProvider) Token(ctx context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cached != "" {
		return p.cached, nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, os.Getenv("VAULT_ADDR")+"/v1/secret/data/pagath", nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("X-Vault-Token", os.Getenv("VAULT_TOKEN"))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Vault respondió %d", response.StatusCode)
	}
	var body struct {
		Data struct {
			Data struct {
				AccessToken string `json:"accessToken"`
			} `json:"data"`
		} `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		return "", err
	}
	p.cached = body.Data.Data.AccessToken
	return p.cached, nil
}

// InvalidateToken descarta solo el token rechazado, sin tocar uno más nuevo.
func (p *vaultTokenProvider) InvalidateToken(_ context.Context, token string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cached == token {
		p.cached = ""
	}
	return nil
}

client, err := pagath.NewClient(pagath.Config{
	Environment:   pagath.Production,
	TokenProvider: &vaultTokenProvider{},
})
```

En las pruebas, basta un proveedor fijo que devuelva siempre el mismo token y cuyo `InvalidateToken` no haga nada. Con un proveedor, `client.Auth.RevokeToken` devuelve un error `invalid_argument`: la revocación es tuya.

**Guardar el `ClientSecret` en Vault no es lo mismo que un Vault que entrega el token.** Si guardas el `ClientSecret` en Vault y lo lees al arrancar, sigues usando credenciales: pasas `ClientID` y `ClientSecret`, y el SDK obtiene y renueva el token. Si Vault entrega el token ya emitido, usas un proveedor y el SDK no renueva nada: la renovación es tuya.

### Qué combinación usar

| Configuración | Cuándo usarla | Quién renueva el token |
| --- | --- | --- |
| Solo credenciales (`ClientID` y `ClientSecret`) | Una réplica, o réplicas que pueden pedir cada una su token. Es lo habitual. | El SDK |
| Credenciales y almacén (`TokenStore`) | Varias réplicas que quieren compartir un token. | El SDK |
| Proveedor (`TokenProvider`) | No tienes el `ClientSecret`, ya obtienes los tokens por tu cuenta o estás en pruebas. | Tú |

Estas combinaciones hacen que `NewClient` devuelva un `*pagath.Error` con código `invalid_argument`:

| Combinación | Motivo |
| --- | --- |
| `TokenStore` y `TokenProvider` | Con un proveedor, el SDK no obtiene el token, así que no hay nada que compartir. |
| `TokenStore` sin `ClientID` ni `ClientSecret` | El SDK necesita las credenciales para renovar el token que el almacén guarda. |
| `TokenRenewalMargin` y `TokenProvider` | Con un proveedor, el SDK no renueva el token. |
| Ni `TokenProvider` ni `ClientID` y `ClientSecret` | No hay forma de obtener un token. |
| `TokenRenewalMargin` negativo | Un margen negativo no tiene sentido. |

## Ejemplos ejecutables

Cada operación tiene un ejemplo que `go test` compila y ejecuta contra un transporte HTTP falso, y que pkg.go.dev muestra junto a su documentación: [`example_test.go`](example_test.go).

## Compatibilidad

- API v1 y webhooks v1 (`schemaVersion: "v1"`). El SDK rechaza una respuesta de otra versión de API o un webhook de otro esquema.
- Go 1.26 o superior.
- Desde `1.0.0` el módulo sigue SemVer estricto: los cambios incompatibles solo llegan en una versión mayor, que en Go exige una ruta de módulo nueva (`/v2`).

## Más información

- [Referencia en pkg.go.dev](https://pkg.go.dev/github.com/athendat/pagath-sdk-go)
- [Documentación de Pagath](https://docs.pagath.cu) y [primeros pasos](https://docs.pagath.cu/primeros-pasos/)
- [Recibir webhooks](https://docs.pagath.cu/guias/webhooks/)
- [Catálogo de errores](https://docs.pagath.cu/referencia/errores/)

## Licencia

MIT (ver `LICENSE`).
