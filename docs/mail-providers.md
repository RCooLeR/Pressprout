# Mail provider support

Pressprout currently sends through generic SMTP, the Postmark Email API, Amazon SES API v2, the Mailgun API and the SendGrid API. It does not yet match FluentSMTP's native provider catalog. A provider offering SMTP may work through the generic connection when it supports the authentication and TLS modes below; that is not a native API adapter or an OAuth mailbox connection.

| Connection | Sending | Credentials | Acceptance receipt | Provider event intake | Local recipient suppression |
| --- | --- | --- | --- | --- | --- |
| SMTP | SMTP relay | Optional username/password using AUTH PLAIN over verified TLS; unauthenticated relay also supported | No provider receipt ID; the attempt records the relay result | None | None |
| Postmark | Native Email API | Server token in a private worker-host file | Private message ID, retained only with the accepted attempt | Optional authenticated delivery, bounce and complaint reports | None |
| Amazon SES | Native API v2 | AWS deployment credential chain | Private message ID, retained only with the accepted attempt | None | None |
| Mailgun | Native Email API in US, EU or AU | Sending key in a private worker-host file | Private message ID, retained only with the accepted attempt | None | None |
| SendGrid | Native Email API, global or EU | API key in a private worker-host file | Optional private X-Message-ID, retained only with the accepted attempt | None | None |

SMTP supports STARTTLS and implicit TLS with certificate verification and TLS 1.2 or later. STARTTLS is required when selected; a relay that does not offer it fails. Plaintext mode is limited to an explicitly allowed local relay, and credentials are not sent without TLS. There is no XOAUTH2, OAuth browser connection, refresh-token store, Gmail API adapter or Microsoft Graph mail adapter. The Desk's sign-in identity provider is a separate feature.

## Send through the local server before configuring a provider

An operator can opt a worker into the server's local mail transfer agent (MTA),
such as Postfix or Exim, with `--mail-local-fallback` or
`PRESSPROUT_MAIL_LOCAL_FALLBACK=true`. The default is off. The worker submits queued
mail to **127.0.0.1:25**, without authentication or TLS. Pressprout does not install
an MTA, invoke a `sendmail` executable or deliver directly to recipient MX servers.
An MTA must already accept local submissions in the worker's network namespace;
in a container, loopback refers to that container, not its host.

```sh
pressprout worker --mail-local-fallback --account-recovery-key-file /run/secrets/recovery-key
```

Use the normal deployment database and site settings. Password recovery still
requires `serve` to have an admin origin, a valid `--account-recovery-from` mailbox
and the same recovery key as the worker, and the account must have a verified
recovery address. Enabling local fallback does not enable password recovery by
itself. It applies to all queued mail for the site, including recovery messages;
no email is sent outside the durable queue.

The fallback activates only after a successful database snapshot establishes that
the site's mail routes have **never** been configured: both the route version and
its durable change counter are zero. Saving site routes replaces local delivery
within the usual worker reload interval. Removing those routes stops delivery,
including after a worker restart; removal does not reactivate this fallback.
Database errors, invalid routes and unavailable credential files pause delivery.
The flag cannot be combined with a deployment routes file or individual SMTP
settings. To use a local MTA as a fallback for an already configured provider,
instead add a named SMTP connection at `127.0.0.1:25` with `"mode":"plain"` and
`"allow_local_plaintext":true`, and select it as the routes' explicit fallback.

Worker diagnostics retain `"configuration":"site"` and report
`"local_fallback":true` when opted in. While selected, they also report
`"local_fallback_active":true`, default connection `local-server` and its loopback
SMTP settings. These describe configuration, not MTA availability or delivery.
The same `local-server` connection key appears in delivery attempt history.
An SMTP acknowledgement records acceptance by the local MTA, not delivery to a
mailbox. A lost acknowledgement remains unknown and is not automatically retried
or switched to a provider. Inspect the MTA's queue and logs before reconciliation.

The server operator remains responsible for the MTA's outbound delivery, queue,
domain authentication and DNS. A host with outbound SMTP blocked, rejected sender
identity or unsuitable DNS may deliver nothing; messages are not guaranteed to
reach even the spam folder. Use the normal test-message workflow and check the
recipient mailbox before relying on this path for password recovery.

For the native connections, follow [Amazon SES configuration](ses-mail.md), [Mailgun configuration](mailgun.md), [SendGrid configuration](sendgrid-mail.md) and [Postmark event configuration](postmark-events.md). Event intake does not activate itself when a sending connection is saved. Postmark requires explicit server/stream binding, independent deployment secrets and an operator-controlled activation generation. A receiving-server delivery report is not evidence that a message reached the inbox or was read. Bounce/complaint reports are currently informational; Pressprout does not yet use them to block future mail, reactivate recipients or synchronize provider suppression lists.

## Other providers

The [FluentSMTP provider catalog](https://fluentsmtp.com/docs/configurable-email-delivery-providers/) also lists Gmail/Google Workspace, Outlook/Microsoft 365, Brevo, SMTP2GO, SparkPost, Elastic Email, Netcore/Pepipost, Cloudflare Email and toSend. Pressprout has no native send adapter, mailbox OAuth lifecycle or event adapter for those providers today. Generic SMTP compatibility depends on the particular service/account accepting the supported protocol and authentication; it is not guaranteed by this list. Provider-side access, sender verification, quotas and marketing-mail permissions remain account-specific.

Do not enter an API key into an arbitrary SMTP password field unless the provider's own SMTP instructions require it. Do not disable TLS verification to make a connection work. Additional native adapters and mailbox OAuth are separate implementation work; the presence of a provider in this comparison is not an installed capability.

## Routing, rotation and operational checks

Tools → Mail → Transport manages named SMTP, Postmark, SES, Mailgun and SendGrid connections, a default connection, sender-specific routes, sender overrides and explicit fallback settings. A worker using site-managed routes reloads the current configuration within ten seconds. If it cannot load the current version, it pauses delivery instead of retaining obsolete credentials. After rotating SMTP, Postmark, Mailgun or SendGrid credential files on all workers, use **Reload credentials** and check each worker's reported generation and load status. Workers with a deployment routes file or individual SMTP configuration keep their deployment configuration and require a restart. SES credential rotation follows its deployment credential provider.

The routes document contains references to private files, not their contents. SES keys, profiles and workload identities stay outside that document. A configured reference or worker status does not prove that the remote provider will authorize a send. The operator's test-message action exercises the queued delivery path to the specified address; inspect the actual receiving mailbox and provider records when verifying a deployment.

Durable attempts distinguish queued work, acceptance, known failures and uncertain results. Once a provider may have accepted a message, a lost acknowledgement is **unknown**. A fallback does not silently resend that attempt. Inspect provider records and use the existing reconciliation workflow before authorizing another cycle. API acceptance and provider event facts remain separate; a webhook does not automatically resolve an unknown send. No local exactly-once delivery guarantee is claimed.

Private receipt identifiers expire with the original mail retention deadline and are not exposed by the normal mail-detail API. Postmark event facts have their own bounded intake/deduplication and may not outlive that deadline. A supported restore holds uncertain queued/leased mail and disarms Postmark intake; recheck external outcomes and deliberately re-arm before resuming. See [mail and forms](platform-services.md#mail-and-forms) and [Postmark reports](postmark-events.md) for those recovery boundaries.

Transport, queue, routing and event contracts have local fake-provider and disposable-database coverage. Those tests do not certify a customer's DNS, account reputation, production mailbox delivery or provider quota. SPF, DKIM, DMARC, sender verification and the chosen provider's current requirements still need to be configured for the deployed sending domain.
