package fake

import (
	"fmt"
	"net/http"
	"time"

	"github.com/guttovms/insiste/internal/provider"
)

const Customer = "Maria Exemplo"

func Notice(name provider.Name, secret, id string, now time.Time) (http.Header, []byte) {
	h := http.Header{"Content-Type": {"application/json"}}
	if name == provider.Shopify {
		body := fmt.Appendf(nil, `{"id":1001,"customer":{"first_name":%q},"total_price":"149.90"}`, Customer)
		h.Set("X-Shopify-Topic", "orders/create")
		h.Set("X-Shopify-Webhook-Id", id)
		h.Set("X-Shopify-Hmac-Sha256", provider.SignShopify(secret, body))
		return h, body
	}
	body := fmt.Appendf(nil, `{"id":%q,"object":"event","type":"payment_intent.succeeded","data":{"object":{"amount":14990,"currency":"brl","shipping":{"name":%q}}}}`, id, Customer)
	provider.NewStripe(secret).Sign(h, body, now)
	return h, body
}
