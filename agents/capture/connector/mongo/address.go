package mongo

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const defaultMongoPort = 27017

// AddressFromDSN parses the connection address (host:port, non-credential) from the DSN env var —
// used by the runner to assemble the Readiness probe target. Credentials stay inside the env
// var only (error messages mention the variable name, never echo its value). mongodb+srv goes
// through SRV record resolution (same semantics as the driver); multi-host takes the first
// (probe surface only needs one reachable representative).
func AddressFromDSN(envName string) (string, error) {
	dsn := os.Getenv(envName)
	if dsn == "" {
		return "", fmt.Errorf("mongo: environment variable %s not set (mongodb DSN)", envName)
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "mongodb" && u.Scheme != "mongodb+srv" {
		return "", fmt.Errorf("mongo: parse dsn from %s: want mongodb:// URI", envName)
	}
	host := u.Host
	if i := strings.IndexByte(host, ','); i >= 0 {
		host = host[:i]
	}
	if u.Scheme == "mongodb+srv" {
		h := strings.TrimSuffix(host, ":"+strconv.Itoa(defaultMongoPort))
		_, recs, err := net.LookupSRV("mongodb", "tcp", h)
		if err != nil || len(recs) == 0 {
			return "", fmt.Errorf("mongo: srv lookup %s via %s: %w", h, envName, err)
		}
		return net.JoinHostPort(recs[0].Target, strconv.Itoa(int(recs[0].Port))), nil
	}
	if !strings.Contains(host, ":") {
		host = net.JoinHostPort(host, strconv.Itoa(defaultMongoPort))
	}
	return host, nil
}
