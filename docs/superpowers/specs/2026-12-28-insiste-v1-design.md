# Insiste v1: desenho

Data: 2026-12-28. Desenho geral aprovado; este documento detalha as decisões e é atualizado a cada etapa.

## 1. Objetivo

Evitar que uma loja perca avisos de venda (webhooks) da Stripe e da Shopify quando o servidor dela está fora do ar. O Insiste recebe o aviso no lugar da loja, guarda e tenta entregar até ela aceitar.

**A dor:** a Shopify tenta entregar um aviso [8 vezes em 4 horas e depois apaga a assinatura](https://shopify.dev/docs/apps/build/webhooks/verify-deliveries), se ela foi criada pela Admin API. A Stripe insiste por três dias e [ensina a buscar o que faltou com um script](https://docs.stripe.com/webhooks/process-undelivered-events). Não temos dado de quantas vendas se perdem assim, então o README não vai citar nenhum número.

**O que já existe:** Hookdeck, Convoy e Svix resolvem problemas parecidos. O Insiste é um projeto de portfólio, menor e específico, e o README dirá isso.

**Público:** loja que recebe avisos da Stripe ou da Shopify em um servidor próprio.

**Pronto quando:**

1. um aviso assinado chega à loja com assinatura válida, mesmo entregue horas depois;
2. na prova da seção 11, com a loja 5 horas fora do ar, os 1.000 avisos enviados chegam;
3. a infraestrutura é criada e apagada com um comando do Terraform, depois da preparação única da conta (local do estado e acesso do GitHub);
4. o projeto roda em outra máquina, sem conta na AWS, seguindo só o README.

## 2. Fora desta versão

Painel web, outras plataformas, várias lojas, os novos Shopify Events (só os webhooks clássicos entram), filtro ou transformação de avisos, garantia de ordem, Kubernetes e domínio próprio.

O Kubernetes ficou de fora porque o serviço gerenciado da AWS é cobrado por hora e um sistema deste tamanho não precisa dele.

## 3. Tecnologia

- Go 1.27.
- AWS: Lambda com endereço público próprio (function URL), SQS, DynamoDB, Parameter Store, CloudWatch, SNS e S3, que só guarda o estado do Terraform.
- Terraform para a infraestrutura e GitHub Actions para testes e deploy.
- Testes com Testcontainers, ElasticMQ (no lugar do SQS) e DynamoDB Local.

| Decisão | Alternativa descartada | Motivo |
|---|---|---|
| Lambda | Servidor sempre ligado | Só roda quando chega aviso e tem cota gratuita permanente |
| SQS como única gravação na chegada | Gravar no banco e na fila | Com duas gravações, uma pode falhar sem a outra |
| DynamoDB | PostgreSQL | Tem cota gratuita permanente e não exige servidor |
| Parameter Store | Secrets Manager | O parâmetro padrão não é cobrado |
| ElasticMQ e DynamoDB Local | LocalStack | Desde março de 2026 o LocalStack [exige conta](https://blog.localstack.cloud/the-road-ahead-for-localstack/) |
| Function URL | API Gateway | Não precisamos de nada além de um endereço HTTPS |

## 4. Partes do sistema

```
Stripe / Shopify ──► recepção ──► fila ──► entrega ──► loja
                                   ▲          │
                     comando ──────┘          ▼
                        ▲                 histórico
                        └─────────────────────┘
```

| Parte | Responsabilidade | Depende de |
|---|---|---|
| `provider` | Conferir e refazer a assinatura da Stripe e da Shopify, e achar o identificador do aviso | Nada |
| `intake` | Receber, conferir, gravar na fila e responder | `provider` e fila |
| `delivery` | Decidir o que fazer com cada mensagem, entregar e marcar a próxima tentativa | `provider`, fila, histórico e relógio |
| `history` | Situação, tentativas e conteúdo de cada aviso | DynamoDB |
| `cmd/insiste` | Comando para listar, ver e reenviar avisos | `history` e fila |
| `cmd/local` | Rodar tudo em um computador, sem AWS | Todas |
| `shop` | Loja falsa. Pode ser desligada no computador, mas não na AWS, onde o endereço é público | `provider` |

`provider` e as regras de `delivery` são Go puro, sem AWS, e são testados sozinhos. A hora vem sempre de um relógio injetado.

O código, o comando e o README são em inglês. A especificação e os planos são em português.

## 5. Dados

**Mensagem na fila:** origem (`stripe` ou `shopify`), identificador do aviso, corpo original comprimido, cabeçalhos que serão repassados, data de chegada, código da rodada e hora de início da rodada.

Uma **rodada** é um conjunto de tentativas de entregar um aviso. A recepção abre a primeira. Um reenvio abre outra. O código é nosso, e não o da mensagem do SQS, porque esse muda quando a mensagem é devolvida da fila de falhas.

**Tabela única no DynamoDB**, com três tipos de item por aviso:

| Item | Conteúdo |
|---|---|
| Situação | `pendente`, `entregue` ou `desistiu`, rodada atual e seu início, número de tentativas, hora da próxima e datas |
| Conteúdo | Corpo comprimido e cabeçalhos. Gravado uma vez |
| Tentativa | Rodada, número, hora, código de resposta ou tipo de erro e duração. Só recebe linhas novas |

O conteúdo é separado porque o DynamoDB [cobra a atualização pelo tamanho do item inteiro](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/read-write-operations.html). Junto da situação, um aviso de 10 KB custaria dez vezes mais a cada tentativa.

Um índice contém só os avisos `pendente` e `desistiu`, que são os que alguém precisa procurar.

**Identificador do aviso:** o campo `id` do evento na Stripe e o cabeçalho `X-Shopify-Webhook-Id` na Shopify. O `X-Shopify-Event-Id` não serve, porque [se repete em entregas diferentes](https://shopify.dev/docs/apps/build/webhooks/verify-deliveries).

**Tamanho:** o corpo comprimido pode ter até 350 KB, porque um item do DynamoDB vai até 400 KB. A verificação é feita na chegada. Um aviso maior recebe 413 e gera alerta, para não ser aceito e depois falhar.

## 6. Fluxo

### Chegada

1. O aviso chega em `/stripe` ou `/shopify`. Outro caminho recebe 404.
2. A assinatura é conferida. Se for inválida, 401 e nada é gravado.
3. A mensagem é gravada na fila.
4. Só depois da gravação a resposta é 200. Se ela falhar, a resposta é 500, e a própria Stripe ou Shopify tenta de novo.

### Decisão da entrega

| Situação do aviso | Rodada da mensagem | O que acontece |
|---|---|---|
| Não existe | Qualquer | Cria como `pendente` e entrega |
| `pendente` | A atual | Entrega |
| `pendente` | Outra | Descarta: já há uma rodada em andamento |
| `pendente`, com a próxima tentativa atrasada mais de 15 minutos | Outra | Abre uma rodada nova e entrega: a mensagem anterior se perdeu |
| `entregue` ou `desistiu` | A atual | Descarta: a fila repetiu a mensagem |
| Qualquer | Iniciada antes da atual | Descarta: uma rodada mais nova já assumiu |
| `entregue` ou `desistiu` | Outra, mais nova | Abre uma rodada nova e entrega |

A linha do atraso entrou depois da revisão da etapa 1. Sem ela, um aviso cuja mensagem sumisse da fila ficaria preso como `pendente`, e nem o reenvio manual funcionaria. Se a mensagem antiga ainda existir, ela é descartada, porque a rodada dela começou antes da atual.

A última linha é proposital. Se alguém clicar em "reenviar" no painel da Stripe depois de uma entrega, o aviso vai de novo para a loja. Na dúvida, o Insiste entrega: repetir é melhor do que perder.

### Entrega

- O corpo vai para a loja byte a byte como chegou, com os cabeçalhos da origem.
- **Stripe:** a assinatura é refeita com a hora atual e o mesmo segredo. A biblioteca oficial [recusa assinaturas com mais de 5 minutos](https://github.com/stripe/stripe-go/blob/master/webhook/client.go), então a original não serviria.
- **Shopify:** a assinatura original é repassada, porque cobre só o corpo e não tem hora.
- Qualquer resposta de 200 a 299 é sucesso. Outra resposta, erro de conexão ou espera acima de 10 segundos é falha. Redirecionamentos não são seguidos.

A loja não muda o código. Ela só troca o endereço cadastrado na Stripe ou na Shopify.

### Novas tentativas

As esperas são de 1, 5, 15 e 30 minutos e, depois, de 1 hora, com variação de até 10% para que os avisos não voltem todos juntos. São cerca de 76 tentativas em 3 dias.

Se uma tentativa falha depois de 3 dias do início da rodada, o aviso passa a `desistiu` e gera um alerta. Quando a loja volta, um aviso pendente pode levar até cerca de 1 hora para chegar.

As esperas e o prazo são palpites iniciais e ficam na configuração. O prazo máximo é de 13 dias, porque o SQS guarda uma mensagem por até 14.

### Comando

| Comando | O que faz |
|---|---|
| `insiste list` | Lista os avisos pendentes e os que desistiram |
| `insiste show <id>` | Mostra a situação e as tentativas, sem o conteúdo |
| `insiste resend <id>` | Abre uma rodada nova. Recusa um aviso `pendente`, a não ser que a próxima tentativa esteja atrasada mais de 15 minutos |

## 7. Falhas previstas

| Falha | O que acontece |
|---|---|
| A loja está fora do ar | Novas tentativas por 3 dias e, no limite, `desistiu` com alerta |
| A fila está fora do ar na chegada | Resposta 500. A Stripe ou a Shopify tenta de novo |
| O Insiste inteiro está fora do ar | Valem as tentativas da Stripe e da Shopify, como se ele não existisse |
| A origem envia o mesmo aviso duas vezes durante uma rodada | A segunda mensagem é descartada |
| A entrega funciona, mas o sistema cai antes de anotar | A loja recebe o aviso duas vezes |
| A loja aceita o aviso, mas leva mais de 10 segundos para responder | Conta como falha, e a loja recebe o aviso de novo |
| O sistema cai entre anotar a situação e a tentativa | O histórico fica sem essa linha. As duas gravações não são uma só porque uma falha perderia também a situação, e a loja receberia o aviso de novo |
| A mensagem some da fila | Depois de 15 minutos de atraso, um reenvio da origem ou do comando começa de novo |
| O sistema cai ao marcar a próxima tentativa | A mensagem volta sozinha para a fila em poucos minutos |
| Uma mensagem derruba o programa sempre | O erro da função gera alerta na hora. Depois de 150 recebimentos, cerca de 7 horas, a mensagem vai para a fila de falhas. Corrigido o defeito, ela é devolvida à fila principal e a mesma rodada continua |
| O segredo da Stripe é trocado | Avisos com o segredo novo recebem 401 até a configuração mudar. O alerta de assinaturas inválidas avisa |

**O que o Insiste não garante:** entrega única e ordem. A loja precisa ignorar avisos repetidos, como a Stripe e a Shopify já pedem. O README dirá isso.

O limite de 150 recebimentos fica acima das 76 tentativas normais, para que um aviso saudável nunca caia na fila de falhas.

## 8. Segurança e privacidade

- **Assinatura:** comparação em tempo constante. A da Stripe é recusada na chegada se tiver mais de 5 minutos.
- **Segredos:** no Parameter Store, cifrados. Nunca no código, no Terraform nem nos registros. O programa não inicia sem eles.
- **Endereço da loja:** definido na configuração e só com HTTPS. A exceção é o modo local.
- **Registros do sistema:** identificador, origem, situação e código de resposta. Nunca corpo, assinatura ou segredo.
- **Dados pessoais:** os avisos contêm nome, e-mail e endereço de clientes. Situação, tentativas e conteúdo são apagados 30 dias depois da chegada. A exclusão automática do DynamoDB pode atrasar alguns dias. Um reenvio perto do fim desse prazo não muda a data, mas a rodada em andamento mantém o conteúdo até terminar, no máximo pelo prazo dela.
- **Permissões:** cada função só acessa o que usa. A recepção grava na fila e não lê o histórico.
- **Repositório:** só dados fictícios.

### Conta da AWS

O projeto usa uma conta própria e um perfil chamado `insiste`. O Terraform declara o número da conta em `allowed_account_ids` e recusa qualquer outra. O comando exige o perfil e nunca usa o `default`. Isso existe porque o mesmo computador pode ter acesso a outras contas.

### Deploy

- O GitHub Actions entra na AWS por OIDC, um acesso temporário que dispensa chave guardada no GitHub.
- Só a branch `main` deste repositório pode alterar a infraestrutura. Um PR roda os testes e a validação do Terraform, sem acesso à AWS.

## 9. Custo

Meta: zero. A recomendação é uma conta nova no [plano gratuito](https://docs.aws.amazon.com/awsaccountbilling/latest/aboutv2/free-tier-plans.html), que não gera cobrança e termina em até 6 meses. Ele só vale para quem nunca teve conta na AWS.

| Serviço | Cota mensal gratuita | Na prova das 5 horas, no máximo |
|---|---|---|
| Lambda | 1 milhão de chamadas | 21 mil, incluindo a loja falsa |
| SQS | 1 milhão de pedidos | 21 mil |
| DynamoDB | 25 unidades de escrita por segundo e 25 GB | Cerca de 2 unidades por tentativa |
| CloudWatch | 10 medidas próprias, 10 medidas em alarmes e 3 painéis | 8 medidas próprias, 9 em alarmes e 1 painel |

O maior gasto do SQS não vem dos avisos. A Lambda consulta a fila o tempo todo, mesmo vazia. Com cinco consultas simultâneas de 20 segundos, estimamos cerca de 650 mil pedidos por mês. A primeira amostra na AWS, de 5 minutos, mostrou 6 consultas por minuto, ou cerca de 268 mil por mês. Um dia inteiro, medido na etapa 3, confirmou esse ritmo. A AWS reduziria essas consultas em horas paradas, mas não quando há limite de entregas simultâneas, como aqui. Por isso só uma fila tem consumidor, e a fila de falhas é apenas observada por alarme.

O DynamoDB usa capacidade provisionada, porque é ela que a cota gratuita cobre. O estado do Terraform no S3 ocupa poucos KB. Sem os créditos do plano gratuito, custa uma fração de centavo de dólar por mês, e um aviso de orçamento dispara em 1 centavo.

**Um endereço público pode gerar cobrança em caso de abuso.** Por isso, com ou sem plano gratuito, a recepção e a loja falsa param sozinhas quando uma delas passa de 600 chamadas em uma hora. Se as duas ficassem o mês inteiro logo abaixo desse limite, somariam 893 mil chamadas, dentro da cota. O alarme leva alguns minutos para agir, e até lá cada uma aceita no máximo 10 execuções simultâneas. A entrega respeita o mesmo número: no máximo 10 avisos ao mesmo tempo, para não derrubar uma loja que acabou de voltar. Um deploy não reabre o que foi fechado. Um aviso de orçamento sozinho não basta, porque só avisa.

**Limite conhecido:** gravar um aviso de 350 KB comprimidos gasta cerca de 350 unidades de escrita, e a tabela ganha 15 por segundo. Muitos avisos desse tamanho em poucos minutos atrasam as entregas, inclusive as pequenas. Nada se perde, porque as mensagens continuam na fila.

## 10. Testes

1. **Assinaturas:** válida, inválida, vencida, corpo alterado e cabeçalho ausente. A assinatura refeita da Stripe é conferida com a biblioteca oficial.
2. **Decisão:** todas as linhas da tabela da seção 6, sem AWS.
3. **Esperas:** a sequência completa e a desistência, avançando o relógio.
4. **Fila e banco, em ElasticMQ e DynamoDB Local:** chegada, entrega, nova tentativa, rodada nova e reenvio.
5. **Queda:** o programa para depois de entregar e antes de anotar, e entre a falha e a marcação da próxima tentativa. Nenhum aviso se perde.
6. **Avisos simultâneos:** duas mensagens do mesmo aviso ao mesmo tempo, repetidas 100 vezes. Só uma rodada segue.
7. **Privacidade:** nenhum registro contém o corpo, a assinatura ou o segredo.

ElasticMQ e DynamoDB Local imitam a AWS, mas não a ligação entre a fila e a Lambda. Essa parte só é testada na AWS, na etapa 2.

## 11. A prova

1. A loja falsa roda na AWS e registra o identificador de cada aviso que aceita. A memória da Lambda não serve, porque é descartada.
2. A loja é desligada por 5 horas, mais do que as 4 da Shopify.
3. Nas primeiras 2h30 da queda, 1.000 avisos fictícios e assinados são enviados.
4. A loja volta. As últimas entregas levam até cerca de 1h06, e então os identificadores enviados e os aceitos são comparados.

O limite do disjuntor sobe só durante a prova, porque cerca de 1.000 entregas chegam à loja falsa em pouco mais de uma hora. Uma loja real não tem esse limite.

O README mostra o total enviado, o total entregue, os repetidos, o tempo até o último aviso chegar e o gráfico da fila. O resultado é publicado mesmo que não seja perfeito.

Além disso, um evento real da conta de teste da Stripe passa pelo caminho completo. Não há teste com uma loja real da Shopify, e o README dirá isso.

A prova mostra que o sistema se recupera de uma queda da loja. **Ela não mostra quantas vendas uma loja real perderia sem ele.**

## 12. Observabilidade

- **Medidas:** avisos recebidos, entregues, tentativas com falha, desistências, assinaturas inválidas, avisos grandes demais, erros da entrega e o maior tempo de espera de um aviso pendente. O tempo de espera é medida nossa, porque a da SQS [ignora mensagens recebidas três vezes ou mais](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/SQSDeveloperGuide/sqs-available-cloudwatch-metrics.html).
- **Alertas por e-mail:** desistência, mensagem na fila de falhas, erro na recepção (inclusive quando ela só responde 500) ou na entrega (inclusive quando ela só escreve no registro), aviso grande demais e assinaturas inválidas repetidas.
- Um painel do CloudWatch reúne as medidas e fornece o gráfico da prova.

## 13. Etapas

1. **Núcleo:** assinaturas, recepção, entrega, histórico, comando e modo local. Não precisa de AWS.
2. **Nuvem:** conta, Terraform, deploy pelo GitHub Actions e um aviso percorrendo o caminho real.
3. **Prova:** medidas, alertas, medição do uso da fila vazia e a queda de 5 horas.
4. **Publicação:** README em inglês com o resultado e revisão antes de tornar público.

Cada etapa termina com os testes passando e pode ser mostrada sozinha. Antes do fim do plano gratuito, o ambiente é apagado com o Terraform. O README e o gráfico ficam como registro.

## 14. Antes de cada etapa

- **Etapa 1:** instalar o Go.
- **Etapa 2:** saber se já houve uma conta pessoal na AWS, criar a conta, conferir se o plano gratuito aceita todos os serviços da seção 3, instalar o Terraform e criar o repositório privado no GitHub.
- **Etapa 3:** conferir as cotas gratuitas de medidas e alarmes do CloudWatch.

## 15. Resultados da etapa 2

Medidos na AWS em 2026-12-29, com avisos fictícios.

| Verificação | Resultado |
|---|---|
| Avisos antes de recriar | 20 entregues, com as duas filas vazias no fim. 15 entraram pela recepção e 5 foram postos direto na fila, para montar um lote misto |
| Assinatura errada | `401` na Stripe e na Shopify |
| Controles da loja pela internet | `404` em `/off`, `/on` e `/accepted` |
| Loja fechada | 10 avisos entregues na terceira tentativa, depois de esperas de 56 a 64 segundos e de 271 a 323 segundos |
| Aviso repetido durante a queda | Descartado, sem segunda entrega |
| Falha parcial do lote | A espera personalizada continuou valendo: 62 segundos, e não os 180 da fila. Visto em um lote |
| Disjuntor | Recepção e loja responderam `429` 2 segundos depois do alarme. Reabertas pelo guia |
| Primeira chamada da recepção | Até 228 ms para iniciar. A primeira levou mais 49 ms para responder |
| Aviso grande | 308 KB comprimidos, entregue na primeira tentativa |
| Segundo deploy | Nenhuma mudança |
| Apagar e recriar (critério 3) | 18 recursos apagados em 112 segundos e recriados pelo GitHub em 2 min 55 s. O endereço mudou, o antigo responde `403` e 2 avisos novos foram entregues |
| Registros | Nenhum segredo, assinatura ou nome do cliente fictício |

**O que saiu diferente:** um aviso de 400 KB de base64 aleatório foi recusado com `413`. O compressor padrão do Go quase não reduz esse tipo de texto, então o aviso passou dos 350 KB. JSON comum comprime bem, e o limite não mudou.

**Ao recriar:** a AWS só aceita uma fila com o mesmo nome 60 segundos depois de apagar a anterior. O teste esperou esse tempo antes do deploy.

**O que não foi provado:**

- o disjuntor foi acionado mudando o estado do alarme à mão, sem passar de 600 chamadas em uma hora;
- o uso da fila vazia será medido na etapa 3;
- a fatura será conferida no dia seguinte.

## 16. Resultados da etapa 3

Medidos na AWS de 2026-12-29 a 2026-12-31. Os avisos eram fictícios, exceto o da Stripe.

### A prova

A loja falsa ficou fechada por 5h21. Os 1.000 avisos enviados durante a queda chegaram depois que ela voltou.

| Verificação | Resultado |
|---|---|
| Enviados e aceitos pela recepção | 1.000 de 1.000, em 2h30 |
| Entregues | 1.000 |
| Repetidos | 0 |
| Entregues com a loja fechada | 0 |
| Comparação com o histórico do Insiste | Os 1.000 constam como entregues |
| Metade dos avisos entregue | 34 minutos depois da reabertura |
| Último aviso entregue | 1h05 depois da reabertura. A previsão era até cerca de 1h06 |
| Maior espera de um aviso, do envio à entrega | 6h09 |
| Tentativas | 8.793, das quais 7.793 recusadas pela loja fechada |

![Avisos esperando na fila enquanto a loja estava fechada](../../proof/chart.svg)

O relatório original está em [docs/proof/report.txt](../../proof/report.txt). Um ensaio com 20 avisos e a loja fechada por 3 minutos, feito antes, também entregou tudo, sem repetição.

Nenhum aviso repetido é o resultado desta prova, não uma garantia. O Insiste ainda pode entregar o mesmo aviso duas vezes, como descrito na seção 7.

### Alertas

Cada problema foi provocado de propósito. O tempo vai da causa até a chegada do e-mail.

| Alerta | Tempo |
|---|---|
| Assinaturas inválidas repetidas | 22 segundos |
| Erro na recepção | 34 segundos |
| Desistência | 42 segundos |
| Aviso grande demais | 51 segundos |
| Erro na entrega | 62 segundos |
| Mensagem na fila de falhas | 187 segundos |

### Um evento real da Stripe

Até aqui, o mesmo projeto assinava e conferia os avisos. Em 2026-12-31, um pagamento de teste criado na própria Stripe gerou um `payment_intent.succeeded`, assinado por ela.

| Onde | O que ficou registrado |
|---|---|
| Stripe | Resposta `200` do Insiste |
| Histórico do Insiste | Entregue na primeira tentativa, em 80 ms |
| Loja falsa | O mesmo identificador aceito, no mesmo segundo |

O pagamento foi criado com `stripe trigger`, no terminal do painel, em vez do cartão de teste previsto no plano. Foi um único evento, com a loja aberta.

### Uso

| Serviço | Na prova | Parte da cota mensal gratuita |
|---|---|---|
| Lambda | 10.768 chamadas | 1,1% |
| SQS | Até 25,4 mil pedidos, somando as medidas da fila | 2,5% |

A soma da SQS inclui 6.797 consultas à fila sem mensagem e passou dos 21 mil previstos na seção 9.

**Fila vazia:** em 24 horas sem nenhum aviso, de 2026-12-30 às 3h a 2026-12-31 às 3h, foram 8.637 consultas, sempre 359 ou 360 por hora. Isso dá cerca de 268 mil em 31 dias, 27% da cota mensal. As outras 73% ficam para os avisos.

**Gasto:** US$ 0,001 em dezembro, sem descontar créditos, lido do orçamento da conta em 2026-12-31. A origem provável é o S3, como previsto na seção 9, mas essa leitura não separa por serviço. A AWS pode lançar gastos com atraso, então o valor ainda pode mudar.

### O que saiu diferente

**A queda durou 5h21, e não 5 horas.** O computador que rodava o roteiro dormiu por 22 minutos com a tampa fechada, e o roteiro contava segundos. Na AWS nada parou: só a reabertura atrasou. O roteiro agora espera até um horário.

**O disjuntor disparou depois da prova, sem abuso.** O limite voltou para 600 chamadas 32 minutos depois do relatório. Às 03h32, a última hora não tinha nenhuma chamada, e o alarme usou a hora anterior, com 915 entregas da recuperação. A recepção e a loja falsa fecharam sozinhas e foram reabertas pelo guia. Nenhum aviso se perdeu, porque a fila já estava vazia.

- A opção de tratar a falta de dados como normal não impede isso. A AWS [avalia dados mais antigos](https://docs.aws.amazon.com/AmazonCloudWatch/latest/monitoring/alarms-and-missing-data.html) quando os recentes faltam, e não documenta até onde volta. Aqui voltou uma hora, em uma única observação.
- O guia agora manda esperar pelo menos duas horas depois do relatório.
- Foi também o primeiro disparo por contagem real, que faltava na seção 15.
- Uma loja real não passa por isso, porque o disjuntor só conta as chamadas da recepção e da loja falsa.

### O que falta

- **Shopify:** não há teste com uma loja real.

## 17. Loja lenta

Testes de 2027-01-01 e 2027-01-02, com avisos fictícios, depois do fim da etapa 3. Entre os dois dias entrou uma versão nova do programa, com os rastros desligados na AWS.

### Atraso nos outros avisos

Medido na AWS, uma vez em cada dia. Cada medição teve duas rodadas de 40 avisos, enviadas em 7 a 8 segundos, metade da Stripe e metade da Shopify. Na segunda, a loja falsa levou 7 segundos para responder aos da Stripe e respondeu na hora aos da Shopify. A tabela mostra a espera dos 20 avisos da Shopify, do envio até a loja.

| Dia | Loja | Mediana | Maior espera |
|---|---|---|---|
| 2027-01-01 | Normal | Quase zero | 0,1 segundo |
| 2027-01-01 | Lenta para a Stripe | 30,1 segundos | 46,5 segundos |
| 2027-01-02 | Normal | Quase zero | Menos de 0,1 segundo |
| 2027-01-02 | Lenta para a Stripe | 26,5 segundos | 41,4 segundos |

Os 160 avisos chegaram na primeira tentativa, sem repetição.

A causa provável, pela leitura do código, é que todos dividem a mesma fila, com no máximo duas entregas simultâneas de até cinco avisos, e cada entrega só termina com o aviso mais lento. Outras configurações não foram testadas. Foram só duas medições, com metade dos avisos lentos: elas mostram a ordem de grandeza, não um limite. A diferença entre os dias não indica melhora, porque a versão nova não mudou a fila nem o número de entregas simultâneas.

O comportamento fica como está, porque o Insiste atende uma loja só. Com várias, cada uma precisaria da própria fila.

### Aviso repetido

Testado no computador em 2027-01-01 e na AWS em 2027-01-02, com o limite real de 10 segundos. Nos dois, a loja falsa aceitou o aviso na hora, mas não respondeu a tempo na primeira vez. O Insiste anotou `timeout`, tentou de novo e a entrega foi aceita. A loja recebeu o aviso duas vezes. Na AWS, a segunda tentativa veio 66 segundos depois da primeira falhar.

Em cada teste, outro aviso com resposta em cerca de 6 segundos foi entregue na primeira tentativa, uma vez só.

Nenhum alarme avisa sobre a repetição, porque a entrega termina bem. No histórico, o sinal é uma tentativa com `timeout`.
