# Mail provider support

Pressprout includes automatic direct-to-MX delivery and sends through generic SMTP, the Postmark Email API, Amazon SES API v2, the Mailgun API and the SendGrid API. It does not yet match FluentSMTP's native provider catalog. A provider offering SMTP may work through the generic connection when it supports the authentication and TLS modes below; that is not a native API adapter or an OAuth mailbox connection.

| Connection | Sending | Credentials | Acceptance receipt | Provider event intake | Local recipient suppression |
| --- | --- | --- | --- | --- | --- |
| Built-in | Recipient MX over verified STARTTLS | None | Receiving SMTP server acknowledgement | None | None |
| SMTP | SMTP relay | Optional username/password using AUTH PLAIN over verified TLS; unauthenticated relay also supported | No provider receipt ID; the attempt records the relay result | None | None |
| Postmark | Native Email API | Server token in a private worker-host file | Private message ID, retained only with the accepted attempt | Optional authenticated delivery, bounce and complaint reports | None |
| Amazon SES | Native API v2 | AWS deployment credential chain | Private message ID, retained only with the accepted attempt | None | None |
| Mailgun | Native Email API in US, EU or AU | Sending key in a private worker-host file | Private message ID, retained only with the accepted attempt | None | None |
| SendGrid | Native Email API, global or EU | API key in a private worker-host file | Optional private X-Message-ID, retained only with the accepted attempt | None | None |

SMTP supports STARTTLS and implicit TLS with certificate verification and TLS 1.2 or later. STARTTLS is required when selected; a relay that does not offer it fails. Plaintext mode is limited to an explicitly allowed local relay, and credentials are not sent without TLS. There is no XOAUTH2, OAuth browser connection, refresh-token store, Gmail API adapter or Microsoft Graph mail adapter. The Desk's sign-in identity provider is a separate feature.

## Built-in mail delivery

The former `--mail-local-fallback` option and `PRESSPROUT_MAIL_LOCAL_FALLBACK`
environment variable are deprecated compatibility settings. They are accepted but
do not enable, disable, or select delivery; remove them from deployment settings.

Run the normal worker. When the site has never configured mail routes, it uses
the embedded outbound sender automatically. There is no enable flag, local SMTP
daemon, provider account or inbound listening port. The durable CMS queue owns
retry timing, expiry and reconciliation; the sender delivers one message to one
recipient at a time.

An explicit routes file or SMTP connection takes precedence. Saving site routes
replaces the built-in sender. Removing those routes stops delivery even after a
restart: the durable route generation records the operator's change. Invalid
routes, missing credentials and database failures pause delivery rather than
activate the built-in sender. Previously queued mail remains governed by the
normal retention, retry and recovery-link validity rules.

The sender follows DNS MX preference and uses the recipient domain's address
records only when it has no MX records. A null MX means the domain accepts no
mail. Connections use pinned public IP addresses on TCP 25; private, loopback,
link-local and reserved destinations are refused. STARTTLS with a trusted
certificate for the MX hostname and TLS 1.2 or later is required. There is no
plaintext downgrade. DNS lookup and all connection attempts share a 20-second
budget inside the worker's 30-second attempt deadline. The MIME message is
limited to 2 MiB after rendering.

Password resets and recovery-address confirmation use the existing sealed
queue envelopes, sender configuration, shared recovery key and freshness checks.
The durable submission boundary is recorded before the final SMTP DATA
terminator. An ambiguous acknowledgement becomes `unknown`, with no automatic
resend or transport switch. An accepted message means the receiving SMTP
server acknowledged responsibility; it does not prove inbox delivery.

Worker diagnostics report `configuration: "site"`, `builtin_fallback: true`
and, while selected, `builtin_fallback_active: true`. Its connection key is
`built-in-direct`, transport `direct`, security `starttls`. The same connection
key appears in attempt history. These fields describe selection, not a network
probe. Outcome codes are bounded and redact addresses, server replies and
message contents.

The server still needs outbound TCP 25. Configure SPF to authorize its public
sending IP and arrange matching forward/reverse DNS with the host provider.
Keep the sender domain aligned with the envelope sender. Receiving services
may reject mail from an unconfigured domain or an unsuitable IP rather than
place it in spam. The embedded sender does not configure DNS, sign DKIM, receive
bounces, provide mailboxes, or implement MTA-STS/DANE policy discovery. It checks
the MX server certificate; it does not authenticate DNS answers. A configured
provider remains appropriate where direct outbound access or domain control is
unavailable.

Protocol references: [SMTP routing and acceptance](https://www.rfc-editor.org/rfc/rfc5321),
[null MX](https://www.rfc-editor.org/rfc/rfc7505),
[STARTTLS](https://www.rfc-editor.org/rfc/rfc3207),
[MTA-STS policy](https://www.rfc-editor.org/rfc/rfc8461).
[Gmail's sender requirements](https://support.google.com/mail/answer/81126)
describe the domain authentication, TLS and DNS prerequisites for its recipients.

## Other providers

The [FluentSMTP provider catalog](https://fluentsmtp.com/docs/configurable-email-delivery-providers/) also lists Gmail/Google Workspace, Outlook/Microsoft 365, Brevo, SMTP2GO, SparkPost, Elastic Email, Netcore/Pepipost, Cloudflare Email and toSend. Pressprout has no native send adapter, mailbox OAuth lifecycle or event adapter for those providers today. Generic SMTP compatibility depends on the particular service/account accepting the supported protocol and authentication; it is not guaranteed by this list. Provider-side access, sender verification, quotas and marketing-mail permissions remain account-specific.

Do not enter an API key into an arbitrary SMTP password field unless the provider's own SMTP instructions require it. Do not disable TLS verification to make a connection work. Additional native adapters and mailbox OAuth are separate implementation work; the presence of a provider in this comparison is not an installed capability.

## Routing, rotation and operational checks

For site-managed SMTP passwords and provider tokens, set `--mail-secrets-dir` or
`PRESSPROUT_MAIL_SECRETS_DIR` to the same absolute directory on `serve` and every
`worker`. Use a dedicated private directory (mode `0700`) containing only mail
credentials that the site's mail administrators may use. They control which
relay receives an SMTP password. Keep other secrets and deployment-managed
credentials outside this directory.

Use the absolute path returned by the Desk, such as `/run/pressprout/mail/smtp-password`.
Files must be regular files directly in the directory. Names start with a lowercase
letter and contain up to 48 lowercase letters, digits, hyphens or underscores.
Before upgrading, move any existing site-managed credentials into the directory
and update their references. A worker pauses delivery if a saved route references
an unavailable or disallowed credential. Deployment routes supplied through
`--smtp-routes-file` still accept absolute paths and paths relative to that file.

Tools → Mail → Transport manages named SMTP, Postmark, SES, Mailgun and SendGrid connections, a default connection, sender-specific routes, sender overrides and explicit fallback settings. A worker using site-managed routes reloads the current configuration within ten seconds. If it cannot load the current version, it pauses delivery instead of retaining obsolete credentials. After rotating SMTP, Postmark, Mailgun or SendGrid credential files on all workers, use **Reload credentials** and check each worker's reported generation and load status. Workers with a deployment routes file or individual SMTP configuration keep their deployment configuration and require a restart. SES credential rotation follows its deployment credential provider.

**Test connection** checks the SMTP greeting and STARTTLS or implicit TLS on public hosts.
It never opens the SMTP password file or attempts authentication. Local relays and plaintext
sinks cannot be probed from the Desk. Provider API tests validate local settings and file references.

The routes document contains references to private files. SES keys, profiles and workload identities stay outside that document. To verify authentication and delivery, send a test message through a saved route and check the receiving mailbox and provider records.

Durable attempts distinguish queued work, acceptance, known failures and uncertain results. Once a provider may have accepted a message, a lost acknowledgement is **unknown**. A fallback does not silently resend that attempt. Inspect provider records and use the existing reconciliation workflow before authorizing another cycle. API acceptance and provider event facts remain separate; a webhook does not automatically resolve an unknown send. No local exactly-once delivery guarantee is claimed.

Private receipt identifiers expire with the original mail retention deadline and are not exposed by the normal mail-detail API. Postmark event facts have their own bounded intake/deduplication and may not outlive that deadline. A supported restore holds uncertain queued/leased mail and disarms Postmark intake; recheck external outcomes and deliberately re-arm before resuming. See [mail and forms](platform-services.md#mail-and-forms) and [Postmark reports](postmark-events.md) for those recovery boundaries.

Transport, queue, routing and event contracts have local fake-provider and disposable-database coverage. Those tests do not certify a customer's DNS, account reputation, production mailbox delivery or provider quota. SPF, DKIM, DMARC, sender verification and the chosen provider's current requirements still need to be configured for the deployed sending domain.
