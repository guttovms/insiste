# Insiste, rastros, etapa 1: no computador. Plano de implementação

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Objetivo:** ver, no computador e sem conta em nenhum serviço, o caminho de um aviso: a chegada, cada tentativa recusada e a entrega.

**Arquitetura:** a recepção e a entrega registram suas etapas com a interface do OpenTelemetry, que não faz nada enquanto ninguém liga o envio. A mensagem da fila carrega o rastro da chegada, e cada tentativa cria o seu, ligado a ele. Só `cmd/local` liga o envio, para um Jaeger que roda em container.

**Tecnologia:** Go 1.27, OpenTelemetry Go 1.48.0, Jaeger 2.23.0, Docker Compose.

**Documento de origem:** `docs/superpowers/specs/2027-01-01-tracing-design.md`. Este plano cobre a etapa 1 da seção 10. As etapas 2 e 3 terão planos próprios.

---

## Antes de começar

- Trabalhar em `~/dev/insiste`, na branch `feat/tracing`, que já tem o desenho.
- Nada aqui acessa a AWS ou o Datadog até o merge. **O merge na `main` publica na AWS**, e por isso a tarefa 6 pede o OK do Gustavo.
- Os testes de integração e a tarefa 5 precisam do Docker: `colima start` e `source .local/env.sh`. Antes de ligar ou desligar o Colima, ver com `colima status` e `docker ps` se outra sessão o está usando.
- Neste computador o comando é `docker-compose`, com hífen. O README usa `docker compose`, que é o padrão.
- Terminar a mensagem de cada commit com a linha de coautoria usada na sessão.

### O que já foi verificado

Todo o código abaixo rodou em um clone descartável em 2027-01-01:

- cada tarefa compila e passa sozinha, e a suíte completa passa com o detector de disputas;
- os testes novos das tarefas 1 a 4 falham antes do código, com as mensagens citadas;
- 10 defeitos colocados de propósito são acusados. Na primeira rodada, três passaram: um mostrou código sem uso, que saiu, e dois mostraram testes fracos, que foram corrigidos;
- o modo local rodou com o Jaeger. Um aviso recusado duas vezes apareceu como quatro rastros: a chegada e três tentativas, todas ligadas a ela;
- o `govulncheck` não achou falhas conhecidas nos programas. O exportador traz a `golang.org/x/net` 0.63.0, com a falha GO-2026-7051, e por isso a tarefa 4 pede a 0.64.0.

Não foi verificado: o programa novo rodando na AWS, mesmo com os rastros desligados.

### Diferenças em relação ao desenho

- **O exportador fica em um pacote separado, `internal/tracing/export`.** Com tudo junto, o programa da Lambda passaria de 11,3 MB para 26,1 MB já no merge desta etapa. Separado, fica em 11,6 MB. O aumento grande só chega na etapa 2, se o exportador oficial for mantido.
- **`cmd/lambda` não muda.** Na AWS os rastros ficam desligados, a mensagem da fila continua igual e nenhum registro novo é escrito.
- **Nada no código recusa um rastro vindo de fora.** Ele é ignorado porque ninguém lê esse cabeçalho. Um teste garante que continue assim.

## Arquivos

| Arquivo | Responsabilidade |
|---|---|
| `internal/tracing/tracing.go` | Abrir uma etapa, escrever o rastro como texto e criar a ligação a partir dele |
| `internal/tracing/tracingtest/` | Guardar as etapas em memória, só para testes |
| `internal/tracing/export/` | Enviar os rastros, com limite de 1 segundo e sem repetir |
| `internal/event/event.go` | Levar o rastro na mensagem da fila |
| `internal/intake/intake.go` | Registrar `receive` e `send` |
| `internal/delivery/handler.go` | Registrar `deliver`, `claim`, `post` e `save` |
| `internal/integration/integration_test.go` | O caminho completo e o servidor de rastros fora do ar |
| `cmd/local/main.go`, `compose.yaml`, `README.md` | Ligar o envio e mostrar o resultado |

---

### Tarefa 1: O rastro atravessa a fila

**Arquivos:**
- Criar: `internal/tracing/tracing.go`, `internal/tracing/tracing_test.go`, `internal/tracing/tracingtest/tracingtest.go`
- Modificar: `internal/event/event.go`, `internal/event/event_test.go`, `go.mod`, `go.sum`

- [ ] **Passo 1: baixar as bibliotecas**

```bash
go get go.opentelemetry.io/otel@v1.48.0 go.opentelemetry.io/otel/sdk@v1.48.0 go.opentelemetry.io/otel/trace@v1.48.0
```

- [ ] **Passo 2: escrever os testes**

`internal/tracing/tracingtest/tracingtest.go` (novo):

````go
package tracingtest

import (
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"
)

// Record keeps every step in memory. The tracer is global, so the test cannot be parallel.
func Record(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdk.NewTracerProvider(sdk.WithSpanProcessor(recorder)))
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })
	return recorder
}

func Named(recorder *tracetest.SpanRecorder, name string) []sdk.ReadOnlySpan {
	var found []sdk.ReadOnlySpan
	for _, span := range recorder.Ended() {
		if span.Name() == name {
			found = append(found, span)
		}
	}
	return found
}

func Value(span sdk.ReadOnlySpan, key attribute.Key) any {
	for _, a := range span.Attributes() {
		if a.Key == key {
			return a.Value.AsInterface()
		}
	}
	return nil
}
````

`internal/tracing/tracing_test.go` (novo):

````go
package tracing_test

import (
	"testing"

	"github.com/guttovms/insiste/internal/tracing"
	"github.com/guttovms/insiste/internal/tracing/tracingtest"
	"go.opentelemetry.io/otel/trace"
)

func TestALinkSurvivesTheQueue(t *testing.T) {
	recorder := tracingtest.Record(t)
	ctx, sent := tracing.Start(t.Context(), "send")
	carried := tracing.Carry(ctx)
	sent.End()

	_, later := tracing.Start(t.Context(), "deliver", trace.WithLinks(tracing.Link(carried)))
	later.End()
	links := tracingtest.Named(recorder, "deliver")[0].Links()
	if len(links) != 1 || links[0].SpanContext.SpanID() != sent.SpanContext().SpanID() || links[0].SpanContext.TraceID() != sent.SpanContext().TraceID() {
		t.Fatalf("got %+v, want a link to %v", links, sent.SpanContext())
	}
}

func TestNothingIsCarriedWhenTracingIsOff(t *testing.T) {
	ctx, span := tracing.Start(t.Context(), "send")
	defer span.End()
	if got := tracing.Carry(ctx); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestABadLinkIsIgnored(t *testing.T) {
	recorder := tracingtest.Record(t)
	for _, carried := range []string{"", "not a trace"} {
		_, span := tracing.Start(t.Context(), "deliver", trace.WithLinks(tracing.Link(carried)))
		span.End()
	}
	for _, span := range tracingtest.Named(recorder, "deliver") {
		if len(span.Links()) != 0 {
			t.Fatalf("got %+v", span.Links())
		}
	}
}
````

`internal/event/event_test.go`:

````diff
--- a/internal/event/event_test.go
+++ b/internal/event/event_test.go
@@ -35,6 +35,17 @@ func TestBodySurvivesTheQueueByteByByte(t *testing.T) {
 	}
 }
 
+func TestAMessageWithoutATraceStaysTheSame(t *testing.T) {
+	data, err := json.Marshal(Event{Provider: provider.Stripe, ID: "evt_1"}.NewRound(time.Now()))
+	if err != nil || bytes.Contains(data, []byte(`"trace"`)) {
+		t.Fatalf("got %s, %v", data, err)
+	}
+	var got Message
+	if err := json.Unmarshal(data, &got); err != nil || got.Trace != "" || got.Key() != "stripe/evt_1" {
+		t.Fatalf("got %+v, %v", got, err)
+	}
+}
+
 func TestEachRoundHasItsOwnCode(t *testing.T) {
 	e := Event{Provider: provider.Stripe, ID: "evt_1"}
 	if e.NewRound(time.Now()).Round == e.NewRound(time.Now()).Round {
````

- [ ] **Passo 3: ver falhar**

```bash
go test ./internal/event/ ./internal/tracing/
```

Esperado: FALHA, com `got.Trace undefined` e `no non-test Go files`.

- [ ] **Passo 4: implementar**

`internal/tracing/tracing.go` (novo):

````go
package tracing

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const field = "traceparent"

var format propagation.TraceContext

func Start(ctx context.Context, name string, options ...trace.SpanStartOption) (context.Context, trace.Span) {
	return otel.Tracer("github.com/guttovms/insiste").Start(ctx, name, options...)
}

// Carry writes the current step as text, or nothing when tracing is off.
func Carry(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	format.Inject(ctx, carrier)
	return carrier[field]
}

func Link(carried string) trace.Link {
	return trace.LinkFromContext(format.Extract(context.Background(), propagation.MapCarrier{field: carried}))
}
````

`internal/event/event.go`:

````diff
--- a/internal/event/event.go
+++ b/internal/event/event.go
@@ -28,6 +28,7 @@ type Message struct {
 	Event
 	Round     string    `json:"round"`
 	StartedAt time.Time `json:"started_at"`
+	Trace     string    `json:"trace,omitempty"`
 }
 
 func (e Event) Key() string { return string(e.Provider) + "/" + e.ID }
````

O campo fica em `Message`, e não em `Event`, porque o histórico guarda o `Event`.

- [ ] **Passo 5: ver passar**

```bash
go mod tidy && gofmt -l . && go vet ./... && go test ./internal/event/ ./internal/tracing/
```

Esperado: nenhum arquivo listado pelo `gofmt` e dois `ok`.

- [ ] **Passo 6: commit**

```bash
git add go.mod go.sum internal/tracing internal/event
git commit -m "Carry the trace of a notice through the queue"
```

---

### Tarefa 2: A chegada

**Arquivos:**
- Modificar: `internal/intake/intake.go`, `internal/intake/intake_test.go`

- [ ] **Passo 1: escrever os testes**

`internal/intake/intake_test.go`:

````diff
--- a/internal/intake/intake_test.go
+++ b/internal/intake/intake_test.go
@@ -15,6 +15,8 @@ import (
 	"github.com/guttovms/insiste/internal/event"
 	"github.com/guttovms/insiste/internal/fake"
 	"github.com/guttovms/insiste/internal/provider"
+	"github.com/guttovms/insiste/internal/tracing"
+	"github.com/guttovms/insiste/internal/tracing/tracingtest"
 )
 
 type memoryQueue struct {
@@ -108,3 +110,41 @@ func TestAsksForANewAttemptWhenTheQueueFails(t *testing.T) {
 		t.Fatalf("got %d, want 500", code)
 	}
 }
+
+func TestTheMessageCarriesTheTraceOfTheArrival(t *testing.T) {
+	recorder := tracingtest.Record(t)
+	q := &memoryQueue{}
+	h, body := fake.Notice(provider.Stripe, "s1", "evt_1", time.Now())
+	h.Set("Traceparent", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")
+	post(q, "/stripe", h, body)
+
+	received, sent := tracingtest.Named(recorder, "receive")[0], tracingtest.Named(recorder, "send")[0]
+	if received.Parent().IsValid() || received.SpanContext().TraceID().String() == "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
+		t.Fatal("a public address must not choose the trace")
+	}
+	if sent.Parent().SpanID() != received.SpanContext().SpanID() {
+		t.Fatal("the sending is outside the arrival")
+	}
+	if got := tracing.Link(q.sent[0].Trace).SpanContext.SpanID(); got != sent.SpanContext().SpanID() {
+		t.Fatalf("the message carries %v, want %v", got, sent.SpanContext().SpanID())
+	}
+	if got := tracingtest.Value(received, "insiste.event"); got != "stripe/evt_1" {
+		t.Fatalf("got %v", got)
+	}
+	if got := tracingtest.Value(received, "http.response.status_code"); got != int64(http.StatusOK) {
+		t.Fatalf("got %v", got)
+	}
+}
+
+func TestAForgedNoticeDoesNotNameTheEvent(t *testing.T) {
+	recorder := tracingtest.Record(t)
+	h, body := fake.Notice(provider.Stripe, "another secret", "evt_1", time.Now())
+	post(&memoryQueue{}, "/stripe", h, body)
+	received := tracingtest.Named(recorder, "receive")[0]
+	if got := tracingtest.Value(received, "insiste.event"); got != nil {
+		t.Fatalf("got %v", got)
+	}
+	if got := tracingtest.Value(received, "http.response.status_code"); got != int64(http.StatusUnauthorized) {
+		t.Fatalf("got %v", got)
+	}
+}
````

- [ ] **Passo 2: ver falhar**

```bash
go test ./internal/intake/
```

Esperado: FALHA em `TestTheMessageCarriesTheTraceOfTheArrival`, com `index out of range [0] with length 0`, porque nenhuma etapa foi registrada.

- [ ] **Passo 3: implementar**

`internal/intake/intake.go`:

````diff
--- a/internal/intake/intake.go
+++ b/internal/intake/intake.go
@@ -11,6 +11,10 @@ import (
 
 	"github.com/guttovms/insiste/internal/event"
 	"github.com/guttovms/insiste/internal/provider"
+	"github.com/guttovms/insiste/internal/tracing"
+	"go.opentelemetry.io/otel/attribute"
+	"go.opentelemetry.io/otel/codes"
+	"go.opentelemetry.io/otel/trace"
 )
 
 const maxBody = 6 << 20
@@ -37,7 +41,17 @@ func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
 		w.WriteHeader(http.StatusMethodNotAllowed)
 		return
 	}
+	ctx, span := tracing.Start(r.Context(), "receive", trace.WithSpanKind(trace.SpanKindServer))
+	defer span.End()
+	r = r.WithContext(ctx)
 	id, status, err := h.accept(w, r, name, p)
+	span.SetAttributes(attribute.String("insiste.provider", string(name)), attribute.Int("http.response.status_code", status))
+	if id != "" {
+		span.SetAttributes(attribute.String("insiste.event", string(name)+"/"+id))
+	}
+	if status >= http.StatusInternalServerError {
+		span.SetStatus(codes.Error, "queue")
+	}
 	level := slog.LevelInfo
 	if err != nil {
 		level = slog.LevelWarn
@@ -68,8 +82,15 @@ func (h *Handler) accept(w http.ResponseWriter, r *http.Request, name provider.N
 	}
 	now := h.Now().UTC()
 	e := event.Event{Provider: name, ID: id, Body: packed, Headers: p.Forward(r.Header), ReceivedAt: now}
-	if err := h.Queue.Send(r.Context(), e.NewRound(now)); err != nil {
+	if err := h.send(r.Context(), e.NewRound(now)); err != nil {
 		return id, http.StatusInternalServerError, err
 	}
 	return id, http.StatusOK, nil
 }
+
+func (h *Handler) send(ctx context.Context, m event.Message) error {
+	ctx, span := tracing.Start(ctx, "send", trace.WithSpanKind(trace.SpanKindProducer))
+	defer span.End()
+	m.Trace = tracing.Carry(ctx)
+	return h.Queue.Send(ctx, m)
+}
````

O identificador só entra quando existe, e `accept` só o devolve depois de conferir a assinatura.

- [ ] **Passo 4: ver passar**

```bash
gofmt -l . && go vet ./... && go test -race ./internal/intake/
```

Esperado: `ok`.

- [ ] **Passo 5: commit**

```bash
git add internal/intake
git commit -m "Trace the arrival of a notice"
```

---

### Tarefa 3: Cada tentativa

**Arquivos:**
- Modificar: `internal/delivery/handler.go`, `internal/delivery/handler_test.go`

- [ ] **Passo 1: escrever os testes**

`internal/delivery/handler_test.go`:

````diff
--- a/internal/delivery/handler_test.go
+++ b/internal/delivery/handler_test.go
@@ -4,10 +4,13 @@ import (
 	"bytes"
 	"context"
 	"encoding/json"
+	"errors"
+	"fmt"
 	"io"
 	"log/slog"
 	"net/http"
 	"net/http/httptest"
+	"strings"
 	"testing"
 	"time"
 
@@ -15,7 +18,12 @@ import (
 	"github.com/guttovms/insiste/internal/fake"
 	"github.com/guttovms/insiste/internal/history"
 	"github.com/guttovms/insiste/internal/provider"
+	"github.com/guttovms/insiste/internal/tracing"
+	"github.com/guttovms/insiste/internal/tracing/tracingtest"
 	"github.com/stripe/stripe-go/v87/webhook"
+	"go.opentelemetry.io/otel/attribute"
+	"go.opentelemetry.io/otel/codes"
+	"go.opentelemetry.io/otel/sdk/trace/tracetest"
 )
 
 const secret = "whsec_test"
@@ -193,3 +201,89 @@ func TestTheLogShowsHowLongTheRoundHasWaited(t *testing.T) {
 		t.Fatalf("got %+v", line)
 	}
 }
+
+func TestEachAttemptHasItsOwnTraceLinkedToTheArrival(t *testing.T) {
+	recorder := tracingtest.Record(t)
+	refusals := 2
+	var headers http.Header
+	b := newBench(t, func(w http.ResponseWriter, r *http.Request) {
+		headers = r.Header
+		if refusals > 0 {
+			refusals--
+			w.WriteHeader(http.StatusServiceUnavailable)
+		}
+	})
+	ctx, sent := tracing.Start(t.Context(), "send")
+	b.msg.Trace = tracing.Carry(ctx)
+	sent.End()
+	for range 3 {
+		b.handle(t)
+	}
+
+	attempts := tracingtest.Named(recorder, "deliver")
+	if len(attempts) != 3 {
+		t.Fatalf("got %d traces, want 3", len(attempts))
+	}
+	seen := map[string]bool{sent.SpanContext().TraceID().String(): true}
+	for i, span := range attempts {
+		if id := span.SpanContext().TraceID().String(); seen[id] {
+			t.Fatalf("attempt %d shares a trace", i+1)
+		} else {
+			seen[id] = true
+		}
+		if links := span.Links(); len(links) != 1 || links[0].SpanContext.SpanID() != sent.SpanContext().SpanID() {
+			t.Fatalf("attempt %d: got links %+v", i+1, links)
+		}
+		want := map[string]any{"insiste.event": "stripe/evt_1", "insiste.attempt": int64(i + 1), "insiste.state": "pending", "insiste.failure": "refused"}
+		status := codes.Error
+		if i == 2 {
+			want["insiste.state"], want["insiste.failure"], status = "delivered", nil, codes.Unset
+		}
+		for key, value := range want {
+			if got := tracingtest.Value(span, attribute.Key(key)); got != value {
+				t.Fatalf("attempt %d: %s is %v, want %v", i+1, key, got, value)
+			}
+		}
+		if span.Status().Code != status {
+			t.Fatalf("attempt %d: got %v", i+1, span.Status())
+		}
+	}
+	for _, name := range []string{"claim", "post", "save"} {
+		steps := tracingtest.Named(recorder, name)
+		if len(steps) != 3 || steps[0].Parent().SpanID() != attempts[0].SpanContext().SpanID() {
+			t.Fatalf("%s: got %d steps outside the attempt", name, len(steps))
+		}
+	}
+	if headers.Get("Traceparent") != "" {
+		t.Fatal("the shop received the trace")
+	}
+}
+
+type brokenHistory struct{ History }
+
+func (brokenHistory) Get(context.Context, string) (*history.Record, error) {
+	return nil, errors.New("table private-name is down")
+}
+
+func TestTheTraceNeverShowsTheNotice(t *testing.T) {
+	recorder := tracingtest.Record(t)
+	b := newBench(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
+	address := b.Targets[provider.Stripe].URL
+	b.handle(t)
+	b.Targets[provider.Stripe] = Target{Provider: provider.NewStripe(secret), URL: "http://127.0.0.1:1/hidden"}
+	b.handle(t)
+	b.History = brokenHistory{}
+	if _, err := b.Handle(t.Context(), b.msg, "receipt"); err == nil {
+		t.Fatal("the failure was hidden")
+	}
+
+	sent := fmt.Sprintf("%+v", tracetest.SpanStubsFromReadOnlySpans(recorder.Ended()))
+	if !strings.Contains(sent, "stripe/evt_1") || !strings.Contains(sent, "connection") || !strings.Contains(sent, "internal") {
+		t.Fatalf("the trace should name the event and the failures: %s", sent)
+	}
+	for _, private := range []string{fake.Customer, secret, "v1=", strings.TrimPrefix(address, "http://"), "127.0.0.1:1", "hidden", "private-name"} {
+		if strings.Contains(sent, private) {
+			t.Fatalf("the trace shows %q", private)
+		}
+	}
+}
````

- [ ] **Passo 2: ver falhar**

```bash
go test ./internal/delivery/
```

Esperado: FALHA em `TestEachAttemptHasItsOwnTraceLinkedToTheArrival` e `TestTheTraceNeverShowsTheNotice`.

- [ ] **Passo 3: implementar**

`internal/delivery/handler.go`:

````diff
--- a/internal/delivery/handler.go
+++ b/internal/delivery/handler.go
@@ -14,6 +14,10 @@ import (
 	"github.com/guttovms/insiste/internal/event"
 	"github.com/guttovms/insiste/internal/history"
 	"github.com/guttovms/insiste/internal/provider"
+	"github.com/guttovms/insiste/internal/tracing"
+	"go.opentelemetry.io/otel/attribute"
+	"go.opentelemetry.io/otel/codes"
+	"go.opentelemetry.io/otel/trace"
 )
 
 type History interface {
@@ -53,6 +57,19 @@ func NewClient() *http.Client {
 
 // Handle reports whether the message can leave the queue.
 func (h *Handler) Handle(ctx context.Context, m event.Message, receipt string) (bool, error) {
+	ctx, span := tracing.Start(ctx, "deliver", trace.WithSpanKind(trace.SpanKindConsumer),
+		trace.WithLinks(tracing.Link(m.Trace)),
+		trace.WithAttributes(attribute.String("insiste.provider", string(m.Provider)), attribute.String("insiste.event", m.Key())))
+	defer span.End()
+	done, err := h.handle(ctx, m, receipt)
+	if err != nil {
+		span.SetStatus(codes.Error, "internal")
+	}
+	return done, err
+}
+
+func (h *Handler) handle(ctx context.Context, m event.Message, receipt string) (bool, error) {
+	span := trace.SpanFromContext(ctx)
 	target, ok := h.Targets[m.Provider]
 	if !ok {
 		return false, fmt.Errorf("no target for provider %q", m.Provider)
@@ -63,11 +80,12 @@ func (h *Handler) Handle(ctx context.Context, m event.Message, receipt string) (
 	}
 	if rec == nil {
 		h.Log.InfoContext(ctx, "dropped", "event", m.Key())
+		span.SetAttributes(attribute.String("insiste.state", "dropped"))
 		return true, nil
 	}
 
 	a := history.Attempt{Round: m.Round, Number: rec.Attempts + 1, At: h.Now()}
-	if a.Status, a.Failure, err = h.post(ctx, m, target); err != nil {
+	if a.Status, a.Failure, err = h.tracedPost(ctx, m, target); err != nil {
 		return false, err
 	}
 	a.Took = h.Now().Sub(a.At)
@@ -83,10 +101,17 @@ func (h *Handler) Handle(ctx context.Context, m event.Message, receipt string) (
 			next.State = history.GaveUp
 		}
 	}
+	age := int(h.Now().Sub(m.StartedAt).Seconds())
 	h.Log.InfoContext(ctx, "attempt", "event", m.Key(), "number", a.Number, "state", next.State, "status", a.Status, "failure", a.Failure,
-		"age_seconds", int(h.Now().Sub(m.StartedAt).Seconds()))
+		"age_seconds", age)
+	span.SetAttributes(attribute.Int("insiste.attempt", a.Number), attribute.String("insiste.state", string(next.State)),
+		attribute.Int("insiste.age_seconds", age), attribute.Int("insiste.wait_seconds", int(wait.Seconds())))
+	if a.Failure != "" {
+		span.SetAttributes(attribute.String("insiste.failure", a.Failure))
+		span.SetStatus(codes.Error, a.Failure)
+	}
 
-	if err := h.History.Save(ctx, *rec, next, a); err != nil {
+	if err := h.save(ctx, *rec, next, a); err != nil {
 		return false, err
 	}
 	if next.State != history.Pending {
@@ -95,7 +120,15 @@ func (h *Handler) Handle(ctx context.Context, m event.Message, receipt string) (
 	return false, h.Queue.Delay(ctx, receipt, wait)
 }
 
+func (h *Handler) save(ctx context.Context, seen, next history.Record, a history.Attempt) error {
+	ctx, span := tracing.Start(ctx, "save")
+	defer span.End()
+	return h.History.Save(ctx, seen, next, a)
+}
+
 func (h *Handler) claim(ctx context.Context, m event.Message) (*history.Record, error) {
+	ctx, span := tracing.Start(ctx, "claim")
+	defer span.End()
 	for range 3 {
 		seen, err := h.History.Get(ctx, m.Key())
 		if err != nil {
@@ -125,6 +158,19 @@ func (h *Handler) claim(ctx context.Context, m event.Message) (*history.Record,
 	return nil, history.ErrChanged
 }
 
+func (h *Handler) tracedPost(ctx context.Context, m event.Message, target Target) (int, string, error) {
+	ctx, span := tracing.Start(ctx, "post", trace.WithSpanKind(trace.SpanKindClient))
+	defer span.End()
+	status, failure, err := h.post(ctx, m, target)
+	if status != 0 {
+		span.SetAttributes(attribute.Int("http.response.status_code", status))
+	}
+	if failure != "" {
+		span.SetStatus(codes.Error, failure)
+	}
+	return status, failure, err
+}
+
 func (h *Handler) post(ctx context.Context, m event.Message, target Target) (int, string, error) {
 	body, err := m.RawBody()
 	if err != nil {
````

Os erros entram no rastro como tipo fixo (`refused`, `timeout`, `connection`, `internal`). A mensagem original pode conter o endereço da loja, que é mantido em segredo.

- [ ] **Passo 4: ver passar**

```bash
gofmt -l . && go vet ./... && go test -race ./internal/delivery/ ./internal/function/
```

Esperado: dois `ok`.

- [ ] **Passo 5: commit**

```bash
git add internal/delivery
git commit -m "Trace each attempt and link it to the arrival"
```

---

### Tarefa 4: O envio que nunca segura um aviso

**Arquivos:**
- Criar: `internal/tracing/export/export.go`, `internal/tracing/export/export_test.go`
- Modificar: `internal/integration/integration_test.go`, `go.mod`, `go.sum`

- [ ] **Passo 1: baixar o exportador e a correção da `x/net`**

```bash
go get go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp@v1.48.0 golang.org/x/net@v0.64.0
```

- [ ] **Passo 2: escrever os testes**

`internal/tracing/export/export_test.go` (novo):

````go
package export

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guttovms/insiste/internal/tracing"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace/noop"
)

// The last export can still write after the time to stop is over.
type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func sendOne(t *testing.T, endpoint string) (string, time.Duration) {
	t.Helper()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", endpoint)
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })
	var logs safeBuffer
	stop, err := Start(t.Context(), "insiste", slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	_, span := tracing.Start(t.Context(), "receive")
	span.End()
	began := time.Now()
	stop()
	return logs.String(), time.Since(began)
}

func TestSendsWhatIsLeftBeforeStopping(t *testing.T) {
	var path, body string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(data)
	}))
	defer server.Close()
	logs, _ := sendOne(t, server.URL)
	if path != "/v1/traces" || !strings.Contains(body, "insiste") || !strings.Contains(body, "receive") {
		t.Fatalf("got %q at %q", body, path)
	}
	if logs != "" {
		t.Fatalf("got %s", logs)
	}
}

func TestAFailureIsOnlyAWarning(t *testing.T) {
	answer := func(status int) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		t.Cleanup(server.Close)
		return server.URL
	}
	hang := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer hang.Close()
	cases := []struct {
		name     string
		endpoint string
		longest  time.Duration
	}{
		{"wrong key", answer(http.StatusForbidden), 500 * time.Millisecond},
		{"too busy, without a new attempt", answer(http.StatusServiceUnavailable), 500 * time.Millisecond},
		{"down", "http://127.0.0.1:1", 500 * time.Millisecond},
		{"no answer", hang.URL, 1500 * time.Millisecond},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			logs, took := sendOne(t, c.endpoint)
			if !strings.Contains(logs, `"level":"WARN"`) || strings.Contains(logs, `"level":"ERROR"`) {
				t.Fatalf("got %s", logs)
			}
			if took > c.longest {
				t.Fatalf("waited %s", took)
			}
		})
	}
}
````

`internal/integration/integration_test.go`:

````diff
--- a/internal/integration/integration_test.go
+++ b/internal/integration/integration_test.go
@@ -4,6 +4,7 @@ import (
 	"bytes"
 	"context"
 	"crypto/rand"
+	"encoding/json"
 	"errors"
 	"flag"
 	"fmt"
@@ -31,8 +32,12 @@ import (
 	"github.com/guttovms/insiste/internal/provider"
 	"github.com/guttovms/insiste/internal/queue"
 	"github.com/guttovms/insiste/internal/shop"
+	"github.com/guttovms/insiste/internal/tracing/export"
+	"github.com/guttovms/insiste/internal/tracing/tracingtest"
 	"github.com/testcontainers/testcontainers-go"
 	"github.com/testcontainers/testcontainers-go/wait"
+	"go.opentelemetry.io/otel"
+	"go.opentelemetry.io/otel/trace/noop"
 )
 
 const secret = "whsec_test"
@@ -457,3 +462,60 @@ func TestALateNoticeIsTakenByOneRoundOnly(t *testing.T) {
 		}
 	}
 }
+
+func TestOneNoticeCanBeFollowedFromArrivalToDelivery(t *testing.T) {
+	recorder := tracingtest.Record(t)
+	s := newSystem(t)
+	s.turn("/off")
+	s.work(t)
+	s.send(t, provider.Stripe, "evt_1")
+	s.waitFor(t, "stripe/evt_1", history.Pending, 2)
+	s.turn("/on")
+	rec := s.waitFor(t, "stripe/evt_1", history.Delivered, 3)
+	for range 50 {
+		if len(tracingtest.Named(recorder, "deliver")) == rec.Attempts {
+			break
+		}
+		time.Sleep(20 * time.Millisecond)
+	}
+
+	sent := tracingtest.Named(recorder, "send")
+	attempts := tracingtest.Named(recorder, "deliver")
+	if len(sent) != 1 || len(attempts) != rec.Attempts {
+		t.Fatalf("got %d arrivals and %d attempts, want 1 and %d", len(sent), len(attempts), rec.Attempts)
+	}
+	for _, span := range attempts {
+		if links := span.Links(); len(links) != 1 || links[0].SpanContext.SpanID() != sent[0].SpanContext().SpanID() {
+			t.Fatalf("got links %+v", links)
+		}
+	}
+
+	out, err := clients.Dynamo.Scan(t.Context(), &dynamodb.ScanInput{TableName: &s.table})
+	if err != nil {
+		t.Fatal(err)
+	}
+	stored, err := json.Marshal(out.Items)
+	if err != nil {
+		t.Fatal(err)
+	}
+	if !strings.Contains(string(stored), "stripe/evt_1") || strings.Contains(string(stored), sent[0].SpanContext().TraceID().String()) {
+		t.Fatalf("the history kept the trace: %s", stored)
+	}
+}
+
+func TestANoticeArrivesWhenTheTracingServerIsDown(t *testing.T) {
+	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
+	s := newSystem(t)
+	stop, err := export.Start(t.Context(), "insiste", s.handler.Log)
+	if err != nil {
+		t.Fatal(err)
+	}
+	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })
+	s.work(t)
+	s.send(t, provider.Stripe, "evt_1")
+	s.waitFor(t, "stripe/evt_1", history.Delivered, 1)
+	stop()
+	if logs := s.logs.String(); !strings.Contains(logs, `"level":"WARN","msg":"tracing"`) || strings.Contains(logs, `"level":"ERROR"`) {
+		t.Fatalf("got %s", logs)
+	}
+}
````

Os tempos do teste são fixos de propósito. Se usassem a constante `limit`, aumentar o limite aumentaria também a régua.

- [ ] **Passo 3: ver falhar**

```bash
go test ./internal/tracing/export/
```

Esperado: FALHA, com `undefined: Start`.

- [ ] **Passo 4: implementar**

`internal/tracing/export/export.go` (novo):

````go
package export

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdk "go.opentelemetry.io/otel/sdk/trace"
)

const limit = time.Second

// Start sends traces to OTEL_EXPORTER_OTLP_ENDPOINT. A failure costs the trace, never the notice,
// so it is only a warning: the alarms count every line with the level ERROR.
func Start(ctx context.Context, service string, log *slog.Logger) (stop func(), err error) {
	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithTimeout(limit), otlptracehttp.WithRetry(otlptracehttp.RetryConfig{}))
	if err != nil {
		return nil, err
	}
	warn := func(err error) { log.Warn("tracing", "error", err) }
	otel.SetErrorHandler(otel.ErrorHandlerFunc(warn))
	provider := sdk.NewTracerProvider(
		sdk.WithBatcher(exporter, sdk.WithBatchTimeout(limit)),
		sdk.WithResource(resource.NewSchemaless(attribute.String("service.name", service))),
	)
	otel.SetTracerProvider(provider)
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		if err := provider.Shutdown(ctx); err != nil {
			warn(err)
		}
	}, nil
}
````

- [ ] **Passo 5: ver passar**

```bash
go mod tidy && gofmt -l . && go vet ./...
go test -race ./internal/tracing/...
source .local/env.sh && go test -race ./internal/integration/
```

Esperado: `ok` em todos. A integração levou cerca de 10 segundos no rascunho, com as imagens já baixadas.

- [ ] **Passo 6: commit**

```bash
git add go.mod go.sum internal/tracing/export internal/integration
git commit -m "Send traces without ever holding a notice"
```

---

### Tarefa 5: Ver no Jaeger

**Arquivos:**
- Modificar: `cmd/local/main.go`, `compose.yaml`, `README.md`
- Criar: `docs/tracing.png`

- [ ] **Passo 1: ligar o envio e acrescentar o Jaeger**

`cmd/local/main.go`:

````diff
--- a/cmd/local/main.go
+++ b/cmd/local/main.go
@@ -18,6 +18,7 @@ import (
 	"github.com/guttovms/insiste/internal/local"
 	"github.com/guttovms/insiste/internal/queue"
 	"github.com/guttovms/insiste/internal/shop"
+	"github.com/guttovms/insiste/internal/tracing/export"
 )
 
 const (
@@ -54,6 +55,13 @@ func run(ctx context.Context, log *slog.Logger) error {
 	if err != nil {
 		return err
 	}
+	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" {
+		stop, err := export.Start(ctx, "insiste", log)
+		if err != nil {
+			return err
+		}
+		defer stop()
+	}
 	clients := awsconn.Local(local.SQSURL, local.DynamoURL)
 	queueURL, err := setup(ctx, clients)
 	if err != nil {
````

`compose.yaml`:

````diff
--- a/compose.yaml
+++ b/compose.yaml
@@ -7,3 +7,9 @@ services:
     image: amazon/dynamodb-local:3.3.2
     ports:
       - '127.0.0.1:8000:8000'
+  jaeger:
+    image: jaegertracing/jaeger:2.23.0
+    profiles: [tracing]
+    ports:
+      - '127.0.0.1:4318:4318'
+      - '127.0.0.1:16686:16686'
````

- [ ] **Passo 2: rodar**

As portas 8080, 8081, 9324, 8000, 4318 e 16686 precisam estar livres. Se o primeiro comando listar algo, parar e perguntar ao Gustavo, sem encerrar o programa de outra sessão.

```bash
lsof -nP -iTCP:8080 -iTCP:8081 -iTCP:9324 -iTCP:8000 -iTCP:4318 -iTCP:16686 -sTCP:LISTEN
source .local/env.sh && docker-compose --profile tracing up -d
OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318 go run ./cmd/local
```

Em outro terminal, com cerca de 8 segundos entre fechar e abrir:

```bash
curl -X POST http://127.0.0.1:8081/off
go run ./cmd/send -n 2
go run ./cmd/insiste -local list
sleep 8
curl -X POST http://127.0.0.1:8081/on
sleep 12
go run ./cmd/insiste -local list
```

Esperado: dois avisos `pending` na primeira lista e `Nothing pending.` na segunda. Nenhum `WARN` ou `ERROR` no primeiro terminal.

- [ ] **Passo 3: conferir e guardar a imagem**

Abrir `http://127.0.0.1:16686` em uma janela de 1280 por 630, escolher o serviço `insiste` e buscar por `insiste.event=stripe/fake_...`, com o identificador da lista.

Esperado: quatro rastros. Um `receive`, dois `deliver` com erro e um `deliver` sem erro. Em um `deliver`, as etapas `claim`, `post` e `save`, e a ligação para a chegada.

Salvar a tela como `docs/tracing.png`, sem cortar depois: no rascunho, o corte pelo `sips` tirou o topo. A interface pode mostrar mais ou menos tentativas, conforme o tempo que a loja ficou fechada. O texto da imagem no README precisa bater com ela.

Para consultar sem a interface, o Jaeger 2 atende em `/api/v3/traces`. O caminho antigo, `/api/traces`, responde `404`.

- [ ] **Passo 4: explicar no README**

`README.md`:

````diff
--- a/README.md
+++ b/README.md
@@ -99,6 +99,23 @@ ATTEMPT  AT                         STATUS  FAILURE  TOOK
 
 `resend` delivers a notice again, and `curl http://127.0.0.1:8081/accepted` shows how many times the shop accepted each one. To finish, press Ctrl+C in the first terminal and run `docker compose down`.
 
+### Follow one notice
+
+With [OpenTelemetry](https://opentelemetry.io), each notice leaves one trace when it arrives and one for each attempt, linked to the arrival. To see them, also start [Jaeger](https://www.jaegertracing.io), and tell Insiste where to send the traces:
+
+```bash
+docker compose --profile tracing up -d
+OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318 go run ./cmd/local
+```
+
+Close the shop, send notices and open it again, as above. Then open <http://127.0.0.1:16686>, choose the service `insiste` and search for the attribute `insiste.event=stripe/fake_...`, with a name from your own list.
+
+![Four traces of the same notice: the arrival, two refused attempts in red and the delivery](docs/tracing.png)
+
+Traces never contain the notice, its signature or the address of your shop. If Jaeger stops, you lose traces, not notices. To finish, press Ctrl+C and run `docker compose --profile tracing down`.
+
+Tracing is off unless you set that variable, and it is not connected on AWS yet.
+
 ## What it does not guarantee
 
 - **Delivery only once.** If Insiste stops right after a delivery, the shop can receive the same notice twice.
````

- [ ] **Passo 5: encerrar só o que foi aberto**

Ctrl+C no primeiro terminal e:

```bash
docker-compose --profile tracing down
```

Sem `--profile tracing`, o Jaeger continua rodando.

- [ ] **Passo 6: commit**

```bash
git add cmd/local compose.yaml README.md docs/tracing.png
git commit -m "Show the traces on the computer with Jaeger"
```

---

### Tarefa 6: Conferência e PR

- [ ] **Passo 1: suíte completa, tamanho e falhas conhecidas**

```bash
test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...
infra/build.sh && stat -f '%z %N' build/bootstrap build/lambda.zip
go version -m build/bootstrap | grep -c exporters/otlp
go run golang.org/x/vuln/cmd/govulncheck@latest ./cmd/...
```

Esperado: tudo `ok`; `bootstrap` perto de 11,6 MB; `0` exportadores no programa da Lambda; `No vulnerabilities found.` Uma falha publicada depois de 2027-01-01 pode aparecer: ler antes de seguir.

- [ ] **Passo 2: conferir que os testes acusam defeitos**

Desfazer cada mudança com `git checkout -- <arquivo>` antes da próxima.

| Defeito colocado | Onde | Teste que deve falhar |
|---|---|---|
| Trocar `trace.WithLinks(tracing.Link(m.Trace))` por `trace.WithLinks()` | `internal/delivery/handler.go` | `TestEachAttemptHasItsOwnTraceLinkedToTheArrival` |
| Trocar `"internal"` por `err.Error()` no estado | `internal/delivery/handler.go` | `TestTheTraceNeverShowsTheNotice` |
| Apagar `m.Trace = tracing.Carry(ctx)` | `internal/intake/intake.go` | `TestTheMessageCarriesTheTraceOfTheArrival` |
| Trocar `if id != ""` por `if true` | `internal/intake/intake.go` | `TestAForgedNoticeDoesNotNameTheEvent` |
| Trocar `log.Warn` por `log.Error` | `internal/tracing/export/export.go` | `TestAFailureIsOnlyAWarning` |
| Trocar `limit = time.Second` por `limit = 5 * time.Second` | `internal/tracing/export/export.go` | `TestAFailureIsOnlyAWarning` |
| Tirar `omitempty` de `trace` | `internal/event/event.go` | `TestAMessageWithoutATraceStaysTheSame` |

- [ ] **Passo 3: revisão**

Rodar `/code-review` na branch e corrigir os achados confirmados.

- [ ] **Passo 4: enviar e abrir o PR (só com o OK do Gustavo)**

O repositório é público: o desenho, este plano e o código ficam visíveis ao enviar.

```bash
git push -u origin feat/tracing
gh pr create --base main --title "Follow one notice from arrival to delivery"
```

Esperado: `test`, `infra (account)` e `infra (app)` verdes, e `deploy` pulado.

- [ ] **Passo 5: merge (só com o OK do Gustavo)**

O merge publica o programa novo na AWS, com os rastros desligados. Depois dele, conferir que o deploy mudou só o código das quatro funções, mandar um aviso fictício e ver a entrega com `insiste show`. Se algo falhar, reverter o PR: a versão anterior lê as mensagens da fila sem mudança.

---

## Cobertura do desenho

| Seção do desenho | Tarefa |
|---|---|
| 1, critério 1 | 5 |
| 4, etapas e campos | 2 e 3 |
| 5, mudanças no código | 1 a 5, menos `cmd/lambda` e `infra`, que são da etapa 2 |
| 6, limite de 1 segundo, sem repetir e só `WARN` | 4 |
| 7, privacidade | 3 |
| 9, testes 1, 2, 3, 5 e 6 | 1 a 4 |
| 9, testes 4 e 7 | Etapa 2, porque dependem da chave do Datadog |
