# Insiste

Insiste receives payment webhooks from Stripe and Shopify in place of your shop, stores them, and keeps trying until your shop accepts them. If your server is down for hours, the notices wait instead of getting lost.

It is a portfolio project, written in Go and running on AWS. [Hookdeck](https://hookdeck.com), [Convoy](https://www.getconvoy.io) and [Svix](https://www.svix.com) are full products for webhooks. Insiste is smaller and does one thing.

## The problem

When a customer pays, Stripe or Shopify calls your server. If the server is down, they try again, but not forever:

- **Shopify** [retries 8 times over 4 hours](https://shopify.dev/docs/apps/build/webhooks/verify-deliveries). After that, it deletes the subscription if it was created with the Admin API, and new notices stop coming too.
- **Stripe** [retries for up to three days](https://docs.stripe.com/webhooks/process-undelivered-events), with growing delays.

Insiste tries for three days with at most about an hour between attempts, records each one, and lets you send a notice again by hand.

## The proof

On AWS, the test shop was closed for 5 hours and 21 minutes, longer than Shopify waits. During that time, 1,000 signed notices were sent to Insiste.

| | |
|---|---|
| Sent | 1,000 |
| Delivered after the shop opened | **1,000** |
| Delivered twice | 0 |
| Half of them delivered | 34 minutes after the shop opened |
| Last one delivered | 1 hour and 5 minutes after the shop opened |

![Notices waiting in the queue: up to 1,000 while the shop was closed, then down to zero after it opened](docs/proof/chart.svg)

The list of what was sent was compared with what the shop logged, and then with the history kept by Insiste. Both agree. The [original report](docs/proof/report.txt) is in this repository.

Those notices were made by this project. Separately, one real event from a Stripe test account, signed by Stripe, was delivered on the first attempt.

**What this does not show:** how many sales a real shop would lose without Insiste. There is no data for that here. It was also never tested with a real Shopify shop.

## How it works

```
Stripe / Shopify ──► intake ──► queue ──► delivery ──► your shop
                                  ▲           │
                   insiste resend ┘           ▼
                                           history
```

1. The **intake** checks the signature, puts the notice in the queue, and only then answers `200`. If the queue fails, it answers `500`, and Stripe or Shopify tries again.
2. The **delivery** sends the notice to your shop, byte for byte. Any answer from 200 to 299 counts as accepted.
3. If the shop fails, the notice waits 1, 5, 15 and 30 minutes, and then 1 hour between attempts, with up to 10% of variation so they do not all return at once.
4. After three days, Insiste gives up and sends an email. The notice stays in the history for 30 days, so you can still send it again.

Your shop keeps its own signature check. Stripe signatures expire after 5 minutes in the official libraries, so Insiste signs again with the same secret at each attempt. Shopify signatures do not expire and are passed on as they came.

## Try it on your computer

You need [Go 1.27](https://go.dev/dl/) and Docker with Compose. You do not need an AWS account: the queue and the database run in containers.

```bash
git clone https://github.com/guttovms/insiste.git
cd insiste
docker compose up -d
go run ./cmd/local
```

This starts Insiste and a test shop. The waits are in seconds here, not minutes. In a second terminal, in the same folder, close the shop and send six notices:

```bash
curl -X POST http://127.0.0.1:8081/off
go run ./cmd/send -n 6
go run ./cmd/insiste -local list
```

Insiste accepted all of them, and they are waiting:

```
EVENT                                    STATE    RECEIVED
stripe/fake_MCXI2WYF2B4F3A5TST3HMOIPBF   pending  2026-12-31T17:46:02Z
shopify/fake_NBMNIXUOXB3CYIKKDB6LGJT7XL  pending  2026-12-31T17:46:02Z
...
```

Open the shop and list them again. Each notice waits for its next attempt, so repeat the second command until it answers `Nothing pending.` It takes less than half a minute:

```bash
curl -X POST http://127.0.0.1:8081/on
go run ./cmd/insiste -local list
```

`show` tells the story of one notice. Use a name from your own list:

```
$ go run ./cmd/insiste -local show stripe/fake_MCXI2WYF2B4F3A5TST3HMOIPBF
stripe/fake_MCXI2WYF2B4F3A5TST3HMOIPBF  delivered  received 2026-12-31T17:46:02Z

ATTEMPT  AT                         STATUS  FAILURE  TOOK
1        2026-12-31T14:46:02-03:00  503     refused  0s
2        2026-12-31T14:46:04-03:00  503     refused  0s
3        2026-12-31T14:46:09-03:00  503     refused  0s
4        2026-12-31T14:46:20-03:00  200              0s
```

`resend` delivers a notice again, and `curl http://127.0.0.1:8081/accepted` shows how many times the shop accepted each one. To finish, press Ctrl+C in the first terminal and run `docker compose down`.

### Follow one notice

With [OpenTelemetry](https://opentelemetry.io), each notice leaves one trace when it arrives and one for each attempt, linked to the arrival. To see them, also start [Jaeger](https://www.jaegertracing.io), and tell Insiste where to send the traces:

```bash
docker compose --profile tracing up -d
OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318 go run ./cmd/local
```

Close the shop, send notices and open it again, as above. Then open <http://127.0.0.1:16686>, choose the service `insiste` and search for the attribute `insiste.event=stripe/fake_...`, with a name from your own list.

![Four traces of the same notice: the arrival, two refused attempts in red and the delivery](docs/tracing.png)

Traces never contain the notice, its signature or the address of your shop. If Jaeger stops, you lose traces, not notices. To finish, press Ctrl+C and run `docker compose --profile tracing down`.

Tracing is off unless you set that variable, and it is not connected on AWS yet.

## What it does not guarantee

- **Delivery only once.** If Insiste stops right after a delivery, or if the shop accepts a notice but takes more than 10 seconds to answer, the shop can receive the same notice twice.
- **Order.** A notice that failed can arrive after a newer one.
- **Speed when the shop is slow.** All notices share one queue, with at most two deliveries at a time of up to five notices each, so slow answers hold back the other notices. In one test on AWS, half of 40 notices went to an address that took 7 seconds to answer. The other half waited 30 seconds at the median and 47 at most, instead of arriving almost at once. None was lost.
- **Surviving its own outage.** If Insiste is down, you are back to the retries of Stripe and Shopify.

Stripe and Shopify already ask you to handle repeated and out-of-order notices, so a shop that follows their guides is ready.

## Running it on AWS

[infra/README.md](infra/README.md) explains the setup, the alerts and the proof. Everything is in Terraform, and GitHub Actions deploys each merge to `main`.

**As it is, it delivers to the test shop, not to yours.** For a real shop, change `STRIPE_TARGET_URL` and `SHOPIFY_TARGET_URL` in [infra/app/functions.tf](infra/app/functions.tf).

It was designed for the free quotas of AWS. The bill for December 2026, with the proof included, was US$ 0.001 before credits when it was read on December 31. With no notices at all, reading the empty queue takes 27% of the monthly quota of SQS. The addresses are public, so a breaker closes the intake after 600 calls in one hour, which also limits how many notices it can receive.

## Choices

| Choice | Instead of | Why |
|---|---|---|
| One write to SQS on arrival | Writing to the queue and the database | With two writes, one can fail without the other |
| Lambda | A server that is always on | It runs only when a notice arrives |
| DynamoDB | PostgreSQL | It has a permanent free quota and no server to keep |
| Delivering again when in doubt | Dropping the notice | A repeated notice can be ignored. A lost one cannot be recovered |

The [full design](docs/superpowers/specs/2026-12-28-insiste-v1-design.md), with the failures it plans for and every measured result, is in Portuguese.

## Tests

```bash
go test ./...
```

The integration tests start their own containers, so Docker must be running.

## License

[MIT](LICENSE)
