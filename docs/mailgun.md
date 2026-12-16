# Mailgun mail transport

Configure a named Mailgun API connection in Tools → Mail → Transport or in a worker routes file:

~~~json
{"version":1,"default":"primary","connections":{"primary":{"transport":"mailgun","region":"eu","domain":"example.org","token_file":"/run/pressprout/mail/mailgun-key"}}}
~~~

Use the region of the verified sending domain (us, eu or au, with AU subject to contract). The domain and token file are required. An optional sender override selects the From address. Each worker reads the token from the referenced file. For site-managed routes, [configure the mail secrets directory](mail-providers.md#routing-rotation-and-operational-checks) as `/run/pressprout/mail` in this example. A deployment routes file can use a path relative to that file. A Mailgun domain sending key can restrict the key to the sending domain.

The worker submits one recipient, plain text and generated HTML, with tracking disabled. This CMS mail model does not support attachments. Existing sender routing and temporary-failure fallback apply. The worker performs one bounded HTTP submission per attempt, without automatic provider HTTP retries or redirects; a confirmed rate limit is temporary. A lost or malformed acknowledgement after submission is unknown and requires operator review before another delivery cycle. A valid provider acknowledgement means Mailgun accepted the message, not that it reached an inbox. The private receipt is retained with the accepted attempt until the mail retention deadline, and is not exposed in operator responses. There is no Mailgun webhook or automatic reconciliation in this feature.

Requests have a 20-second deadline and a 2 MiB serialized body limit; replies are limited to 16 KiB. A success identifier must be nonempty printable ASCII of at most 256 bytes; a malformed or oversized success remains unknown. Rotate the deployment secret on each worker host and reload site-managed credentials using the Mail Transport screen. Workers configured with their own routes file need their own reload or restart process.

Mailgun documents [sending messages](https://documentation.mailgun.com/docs/mailgun/api-reference/send/mailgun/messages/post-v3--domain-name--messages), [regions and rate limits](https://documentation.mailgun.com/docs/mailgun/api-reference/api-overview), and [domain sending keys](https://documentation.mailgun.com/docs/mailgun/user-manual/api-key-mgmt/rbac-mgmt).
