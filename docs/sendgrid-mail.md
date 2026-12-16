# SendGrid mail transport

Configure a named SendGrid connection in Tools → Mail → Transport or a worker routes file:

~~~json
{"version":1,"default":"primary","connections":{"primary":{"transport":"sendgrid","region":"us","token_file":"/run/pressprout/mail/sendgrid-key"}}}
~~~

The region is us for the global endpoint or eu for the EU endpoint. EU sending requires an eligible SendGrid plan, EU subuser and EU sending IP. Configure a verified sender and a server-side API key with Mail Send permission. For site-managed routes, [configure the mail secrets directory](mail-providers.md#routing-rotation-and-operational-checks) as `/run/pressprout/mail` in this example. Deployment routes may use a path relative to their file. An optional sender override applies to this connection. The database does not store the key.

The worker sends one recipient, plain text and generated HTML; the CMS does not support attachments. It disables click, open, subscription and Google Analytics tracking for this send. HTTP 202 means SendGrid accepted the request, not that the message reached an inbox. A single valid X-Message-ID response header is retained privately with the accepted attempt through its original retention deadline. If that header is missing, duplicated, malformed or longer than 256 bytes, the attempt remains accepted without a receipt; it is never retried because the header is absent. X-Message-ID is distinct from SendGrid's sg_message_id and SMTP Message-ID.

The request has a 20-second deadline and a 2 MiB serialized JSON limit; response bodies are bounded to 16 KiB. The worker makes one submission attempt without automatic HTTP retries or redirects. An explicit rate limit is temporary. A lost response or unrecognized server result after the durable submission boundary is unknown and waits for operator review before another delivery cycle. This transport adds no event webhook, automatic reconciliation or local recipient suppression.

For site-managed routes, rotate the token file on each worker and use Reload credentials. Deployment routes and their credentials follow the worker's own restart procedure. See SendGrid's [Mail Send API](https://www.twilio.com/docs/sendgrid/api-reference/mail-send/mail-send), [X-Message-ID](https://www.twilio.com/docs/sendgrid/glossary/x-message-id) and [message ID glossary](https://www.twilio.com/docs/sendgrid/glossary/message-id).
