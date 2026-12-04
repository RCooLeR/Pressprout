package mail

import (
	"slices"
)

// TransportReport describes a worker's delivery configuration for the desk.
// It never carries a password, token, username or file path: credentials are
// reported only as present or absent.
type TransportReport struct {
	// Configuration is "routes" for a routes file, "site" for the site's routes
	// document, "smtp" for the individual SMTP settings, or "none" when the
	// worker has no mail transport.
	Configuration string             `json:"configuration"`
	Default       string             `json:"default,omitempty"`
	Fallback      string             `json:"fallback,omitempty"`
	SenderRoutes  int                `json:"sender_routes"`
	Connections   []ConnectionReport `json:"connections"`
	RecoveryKey   bool               `json:"recovery_key"`
	FailureAlerts bool               `json:"failure_alerts"`
	// BuiltinFallback is automatic direct delivery for never-configured sites.
	// Active describes selection, not network reachability or mailbox delivery.
	BuiltinFallback       bool `json:"builtin_fallback,omitempty"`
	BuiltinFallbackActive bool `json:"builtin_fallback_active,omitempty"`
	// Generation is the version of the site's routes document a worker that
	// reads the site's routes loaded (configuration "site"); zero for none.
	Generation int64 `json:"generation,omitempty"`
	// AttemptedGeneration identifies a document that could not be loaded.
	AttemptedGeneration int64 `json:"attempted_generation,omitempty"`
	// Problem says why such a worker could not load the current document,
	// naming at most a connection key; it then delivers nothing.
	Problem string `json:"problem,omitempty"`
}

// ConnectionReport describes one relay without its credentials.
type ConnectionReport struct {
	// Key is the alias recorded with each attempt; empty for individual SMTP settings.
	Key       string `json:"key,omitempty"`
	Transport string `json:"transport"`
	Address   string `json:"address,omitempty"`
	// Security is "starttls", "implicit" or "plain" for SMTP and "https" for Postmark, SES, Mailgun or SendGrid.
	Security         string `json:"security"`
	Authentication   bool   `json:"authentication"`
	CredentialSource string `json:"credential_source,omitempty"`
	FromAddress      string `json:"from_address,omitempty"`
	MatchReturnPath  bool   `json:"match_return_path,omitempty"`
	MessageStream    string `json:"message_stream,omitempty"`
	// Fallback is the connection a retry after a temporary failure uses.
	Fallback string `json:"fallback,omitempty"`
}

// Describe reports a worker's transport. A nil delivery reports "none".
func Describe(delivery Delivery, failureAlerts bool) TransportReport {
	report := TransportReport{Configuration: "none", Connections: []ConnectionReport{}, FailureAlerts: failureAlerts}
	switch d := delivery.(type) {
	case *SMTP:
		report.Configuration = "smtp"
		connection, recovery := describeTransport(d)
		report.Connections = append(report.Connections, connection)
		report.RecoveryKey = recovery
	case *SiteRoutes:
		routes, generation, problem := d.state()
		if routes != nil {
			report = Describe(routes, failureAlerts)
		}
		report.Configuration, report.Problem = "site", problem
		report.BuiltinFallback = d.builtinFallback != nil
		report.BuiltinFallbackActive = d.builtinFallback != nil && routes == d.builtinFallback
		if problem != "" {
			report.AttemptedGeneration = generation
		} else {
			report.Generation = generation
		}
		if d.recoveryKey != nil {
			report.RecoveryKey = true
		}
	case *Routes:
		report.Configuration, report.Default, report.SenderRoutes = "routes", d.defaultKey, len(d.senders)
		if d.site {
			report.Configuration = "site"
		}
		report.Fallback = d.connections[d.defaultKey].fallback
		keys := make([]string, 0, len(d.connections))
		for key := range d.connections {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			named := d.connections[key]
			connection, recovery := describeTransport(named.transport)
			connection.Key, connection.Fallback = key, named.fallback
			report.Connections = append(report.Connections, connection)
			report.RecoveryKey = report.RecoveryKey || recovery
		}
	}
	return report
}

func describeTransport(transport claimTransport) (ConnectionReport, bool) {
	switch t := transport.(type) {
	case *directTransport:
		return ConnectionReport{Transport: "direct", Security: "starttls"}, t.recoveryKey != nil
	case *SMTP:
		return ConnectionReport{Transport: "smtp", Address: t.config.Address, Security: t.config.Mode,
			Authentication: t.config.Username != "", FromAddress: t.config.FromAddress, MatchReturnPath: t.config.MatchReturnPath,
		}, t.config.RecoveryKey != nil
	case *sendgridTransport:
		return ConnectionReport{Transport: "sendgrid", Address: t.region, Security: "https", Authentication: true,
			FromAddress: t.from}, t.recoveryKey != nil
	case *mailgunTransport:
		return ConnectionReport{Transport: "mailgun", Address: t.region, Security: "https", Authentication: true,
			FromAddress: t.from}, t.recoveryKey != nil
	case *sesTransport:
		return ConnectionReport{Transport: "ses", Address: t.region, Security: "https", CredentialSource: "deployment",
			FromAddress: t.from}, t.recoveryKey != nil
	case *postmarkTransport:
		return ConnectionReport{Transport: "postmark", Security: "https", Authentication: t.token != "",
			FromAddress: t.from, MessageStream: t.stream}, t.recoveryKey != nil
	default:
		return ConnectionReport{Transport: "other"}, false
	}
}
