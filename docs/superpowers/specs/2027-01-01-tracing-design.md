# Insiste: rastros com OpenTelemetry e Datadog

Data: 2027-01-01. Desenho aprovado em 2027-01-01. Complementa o [desenho da v1](2026-12-28-insiste-v1-design.md).

## 1. Objetivo

Mostrar o caminho de um aviso: chegada, fila, cada tentativa recusada e a entrega. Hoje isso exige juntar registros de duas funções à mão.

**Pronto quando:**

1. no computador, sem conta em nenhum serviço, um visitante vê o caminho de um aviso em uma tela;
2. na AWS, depois de uma queda provocada da loja, o Datadog mostra todas as tentativas de um aviso em uma busca;
3. com o Datadog fora do ar ou com a chave errada, nenhum aviso se perde e nenhum alerta falso dispara;
4. nenhum rastro contém corpo, assinatura, segredo, endereço da loja ou número da conta da AWS;
5. o gasto na AWS continua dentro das cotas gratuitas.

## 2. Fora desta versão

- Medidas, registros e alertas no Datadog. Os do CloudWatch continuam como estão.
- A integração do Datadog com a conta da AWS. Ela lê medidas com `GetMetricData`, que é [cobrado](https://docs.datadoghq.com/integrations/guide/aws-integration-and-cloudwatch-faq/), e exigiria dar acesso à conta.
- Rastros da loja falsa e do disjuntor.
- Enviar o rastro para a loja. Ela recebe os mesmos cabeçalhos de hoje.

## 3. Decisões

| Decisão | Alternativa descartada | Motivo |
|---|---|---|
| Biblioteca oficial do OpenTelemetry | Biblioteca do Datadog | O código não fica preso a um fornecedor, e o mesmo programa envia para o Jaeger no computador |
| Enviar direto ao [endereço OTLP do Datadog](https://docs.datadoghq.com/opentelemetry/setup/otlp_ingest/serverless.md) | Extensão do Datadog para Lambda | A extensão exige uma camada na função e mais permissões no deploy, e a documentação só mostra a chave no Secrets Manager, que é pago. Receber OpenTelemetry por ela ainda é [prévia](https://docs.datadoghq.com/serverless/aws_lambda/opentelemetry.md) |
| Um rastro por tentativa, ligado ao da chegada | Um rastro único para tudo | Uma rodada pode durar 3 dias e ter cerca de 76 tentativas. A ligação (span link) é o [padrão do OpenTelemetry para filas](https://github.com/open-telemetry/semantic-conventions/blob/main/docs/messaging/messaging-spans.md) |
| Etapas registradas à mão | Instrumentação automática de HTTP e AWS | A automática grava endereços completos: o da loja, que é secreto, e o da fila, que contém o número da conta |
| Guardar todos os rastros | Amostragem | O volume é pequeno, e o rastro que interessa é o do aviso que falhou |
| Jaeger no modo local | Agente do Datadog | Não exige conta |

## 4. O que é registrado

```
Rastro A (chegada)                Rastros B, C, D... (uma tentativa cada)
receive                           deliver ──ligação──► send
└── send                          ├── claim
                                  ├── post
                                  └── save
```

| Etapa | Campos |
|---|---|
| `receive` | origem, identificador do aviso, código de resposta |
| `send` | nenhum além do tempo |
| `deliver` | origem, identificador, número da tentativa, situação final, tipo de falha, idade do aviso, próxima espera |
| `claim` e `save` | nenhum além do tempo |
| `post` | código de resposta, tipo de falha |

O identificador só entra depois que a assinatura é conferida, como já acontece no registro. Erros entram como tipo fixo (`timeout`, `connection`, `refused`), nunca com a mensagem original, que pode conter endereços. Um rastro que venha no pedido da Stripe ou da Shopify é ignorado, porque o endereço é público.

A busca pelo identificador reúne todas as tentativas, mesmo sem seguir as ligações.

## 5. Mudanças no código

| Onde | Mudança |
|---|---|
| `internal/tracing` (novo) | Liga o envio, lê a chave e envia o que falta antes de a função dormir |
| `event.Message` | Campo opcional `trace`, com o contexto da chegada |
| `intake` e `delivery` | Registram as etapas da seção 4 |
| `cmd/lambda` e `cmd/local` | Ligam ou não o envio |
| `compose.yaml` | Jaeger, opcional, por perfil do Compose |
| `infra/account` | Leitura do parâmetro da chave, só para recepção e entrega |
| `infra/app` | Variável `tracing`, desligada por padrão |

O campo `trace` fica na mensagem, não no aviso, então não vai para o histórico. Mensagens antigas não o têm e continuam válidas, e a versão anterior do programa o ignora. Um reenvio pelo comando não tem ligação com a chegada, mas aparece na busca.

## 6. Envio sem atrapalhar os avisos

A Lambda congela a função assim que ela termina. O que não foi enviado até ali pode se perder, então o envio acontece antes do fim:

- **Recepção:** depois de escrever o `200`. A conexão com a Stripe ou a Shopify pode ficar aberta até o envio terminar.
- **Entrega:** uma vez por lote, depois que todas as mensagens foram tratadas e as esperas, marcadas.

O envio tem limite de **1 segundo e nenhuma nova tentativa**. Passou disso, o rastro é perdido e o aviso segue.

| Falha | O que acontece |
|---|---|
| Datadog fora do ar ou lento | Perde o rastro e escreve um `WARN`. O aviso não muda |
| Chave ausente ou sem permissão | A função inicia sem rastros e escreve um `WARN` |
| Chave errada | O Datadog recusa, com um `WARN` por envio |
| Conta de estudante encerrada | Igual à chave errada, até `tracing` ser desligada |

O nível precisa ser `WARN`: o alerta `insiste-delivery-error` conta qualquer linha `ERROR` da entrega. A chave é lida em uma chamada separada da dos segredos da Stripe e da Shopify, porque uma permissão faltando derrubaria a leitura de todos.

## 7. Segurança e privacidade

- O Datadog passa a receber identificadores de avisos, situação e tempos. Nenhum dado de cliente.
- A chave fica no Parameter Store, cifrada, gravada pelo mesmo método do guia atual. Ela não aparece no Terraform, no GitHub nem nos registros.
- A função é identificada pelo nome, e não pelo ARN recomendado pelo Datadog, que contém o número da conta. O Datadog aceita `cloud.platform` no lugar.
- Um teste percorre todos os campos enviados e falha se achar corpo, assinatura, segredo, chave ou endereço.

## 8. Custo e limites

**Datadog:** o [programa de estudantes](https://studentpack.datadoghq.com/) inclui 10 funções Lambda por mês, e usaríamos 2. Rastros são guardados por [até 15 dias](https://docs.datadoghq.com/tracing/trace_pipeline/trace_retention.md), então a prova precisa virar imagem no repositório.

**AWS:** o custo novo é o tempo de envio. Com 256 MB e o limite de 1 segundo:

| Cenário | Chamadas | Acréscimo máximo | Parte da cota mensal de 400 mil GB-s |
|---|---|---|---|
| Repetir a prova dos 1.000 avisos | 10.768 | 2,7 mil GB-s | 0,7% |
| Abuso logo abaixo do disjuntor, o mês inteiro | 893 mil | 223 mil GB-s | 56% |

O segundo cenário é o motivo do limite de 1 segundo: com 2 segundos, ele passaria da cota. As contas são um teto, porque nem todas essas chamadas enviam rastros.

**Tamanho:** medido em 2027-01-01 com a versão 1.48.0, o programa passa de 11,3 MB para 26,1 MB, e o pacote, de 4,1 MB para 7,9 MB. A causa provável são as dependências de gRPC do exportador, usadas mesmo no envio por HTTP. Hoje a recepção leva até 228 ms para iniciar. **Se passar de 400 ms, o exportador é trocado por um menor, próprio, antes de ligar na AWS.** O número é um palpite: fica longe de qualquer espera da Stripe ou da Shopify.

## 9. Testes

1. **Caminho:** um aviso recusado duas vezes e aceito na terceira gera um rastro de chegada e três de tentativa, todos ligados a ele.
2. **Compatibilidade:** mensagem sem o campo `trace` é entregue, e o histórico não o guarda.
3. **Datadog fora do ar:** servidor que não responde, que responde `403` e que recusa a conexão. O aviso é aceito e entregue, o envio para em 1 segundo e nenhuma linha `ERROR` é escrita.
4. **Chave ausente:** a função inicia.
5. **Privacidade:** o teste da seção 7.
6. **Desligado:** sem a variável, nada é enviado, e os testes atuais passam sem mudança.
7. **Permissões:** o teste do Terraform garante que só a recepção e a entrega leem a chave.

## 10. Etapas

Cada etapa é um PR e pode ser a última.

1. **No computador:** rastros, Jaeger, testes e uma seção no README. Não usa AWS nem Datadog.
2. **Na AWS:** chave, permissão e `tracing` ligada. Medir o início da recepção e a duração com e sem rastros.
3. **Demonstração:** 20 avisos com a loja fechada por 10 minutos. Pelas esperas atuais, cada um falha na chegada, em 1 e em 6 minutos, e é entregue por volta dos 21. A imagem de um deles vai para o README, com a data e os números medidos.

## 11. Antes da etapa 2

- **Confirmar o direito à conta.** O programa vale por até dois anos, [enquanto o participante continuar estudante](https://studentpack.datadoghq.com/), e só para projetos não comerciais. Se não valer, a etapa 1 continua útil sozinha.
- Enviar um rastro de teste do computador para o endereço da região US5, onde ficam as contas de estudante. Isso confirma o endereço e se o plano aceita o envio direto, o que a página do programa não diz.
- Aplicar a mudança de `infra/account`, que é manual, antes do deploy.

**Não sabemos ainda:** se o `200` chega à Stripe antes do fim do envio, e como o Datadog conta funções sem ARN. As duas respostas saem da etapa 2.

O ambiente da AWS será apagado antes de 2027-06-28, como previsto. O README não pode depender dele nem da conta do Datadog.
