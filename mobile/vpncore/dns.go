package vpncore

import (
	"context"
	"net"
	"net/netip"
	"strings"

	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"

	mDNS "github.com/miekg/dns"
)

// systemDNSTransport is sing-box's "local" DNS server on Android: A/AAAA go to the system
// resolver (getaddrinfo via Go's cgo resolver, i.e. the phone's DNS on the real network).
// Other query types get an empty answer (apps fall back to A/AAAA).
type systemDNSTransport struct {
	dns.TransportAdapter
	preferred *local.PreferredDomainResolver
}

var _ adapter.DNSTransport = (*systemDNSTransport)(nil)

func newSystemDNSTransport(ctx context.Context, logger log.ContextLogger, tag string, options option.LocalDNSServerOptions) (adapter.DNSTransport, error) {
	pr, err := local.NewPreferredDomainResolver(ctx, logger, options)
	if err != nil {
		return nil, err
	}
	return &systemDNSTransport{
		TransportAdapter: dns.NewTransportAdapterWithLocalOptions(C.DNSTypeLocal, tag, options),
		preferred:        pr,
	}, nil
}

func (t *systemDNSTransport) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	t.preferred.Start(stage)
	return nil
}

func (t *systemDNSTransport) Reset() {}

func (t *systemDNSTransport) PreferredDomain(domain string) bool {
	return t.preferred.PreferredDomain(domain)
}

func (t *systemDNSTransport) Exchange(ctx context.Context, message *mDNS.Msg) (*mDNS.Msg, error) {
	if resp := t.preferred.Lookup(message); resp != nil {
		return resp, nil
	}
	if len(message.Question) == 0 {
		return dns.FixedResponseStatus(message, mDNS.RcodeFormatError), nil
	}
	q := message.Question[0]
	var network string
	switch q.Qtype {
	case mDNS.TypeA:
		network = "ip4"
	case mDNS.TypeAAAA:
		network = "ip6"
	default:
		return dns.FixedResponse(message.Id, q, nil, C.DefaultDNSTTL), nil
	}
	name := strings.TrimSuffix(q.Name, ".")
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, network, name)
	if err != nil {
		if de, ok := err.(*net.DNSError); ok && de.IsNotFound {
			return dns.FixedResponseStatus(message, mDNS.RcodeNameError), nil
		}
		if len(addrs) == 0 {
			// e.g. no AAAA on an IPv4-only network: answer empty instead of failing the query
			if network == "ip6" {
				return dns.FixedResponse(message.Id, q, nil, C.DefaultDNSTTL), nil
			}
			return nil, err
		}
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.Unmap())
	}
	return dns.FixedResponse(message.Id, q, out, C.DefaultDNSTTL), nil
}

func (t *systemDNSTransport) ExchangeAsync(ctx context.Context, message *mDNS.Msg, callback func(response *mDNS.Msg, err error)) {
	go func() { callback(t.Exchange(ctx, message)) }()
}
