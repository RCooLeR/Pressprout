# Amazon SES mail transport

This worker transport submits mail to Amazon SES API v2. Configure a named `ses` connection in Tools → Mail → Transport, or in a worker routes file:

```json
{"version":1,"default":"ses","connections":{"ses":{"transport":"ses","region":"us-east-1","configuration_set":"transactional"}}}
```

`region` is required; `configuration_set` and `from_address` are optional. Sender routing and explicit fallback work as with the other transports. Verify the sender identity in that SES region, grant the worker's AWS identity `ses:SendEmail`, and review SES sandbox and account sending limits. The configuration set must already exist in the same region. The worker uses the AWS SDK standard deployment credential chain, including environment, shared configuration and workload roles. Configure those credentials and their permissions outside the site's routes document, on every worker host. The desk reports the source as worker managed; this does not prove valid credentials or permission. It does not store or display keys, profiles, or credential paths.

A successful send records that SES accepted a valid receipt; the worker stores the provider message ID privately with the accepted attempt until the mail retention deadline, and acceptance does not establish inbox delivery. A structured rejection fails the attempt; a 429 is temporary. Once the durable submission boundary is crossed, a lost response, other transport failure, malformed receipt or unrecognized response is unknown and requires operator review before another delivery cycle; the worker does not reconcile it with SES. The SDK does not retry mail submissions automatically. SES assigns its own Message-ID. No bounce, complaint or delivery webhook is configured by this transport.

SES requests have a 20-second total deadline and a 2 MiB serialized request limit. Only standard HTTPS regional AWS and AWS China SES endpoints are accepted; other partitions and custom SES endpoints are unsupported. Credential discovery may contact AWS credential services before the mail submission boundary and follows the worker's AWS and network configuration. This is separate from site route reload: rotate deployment credentials through the worker's credential provider or restart the worker as that provider requires.

See AWS documentation for [sending email](https://docs.aws.amazon.com/ses/latest/APIReference-V2/API_SendEmail.html), [credential sources](https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-gosdk.html), [verified identities](https://docs.aws.amazon.com/ses/latest/dg/creating-identities.html), and [sandbox restrictions](https://docs.aws.amazon.com/ses/latest/dg/request-production-access.html).
