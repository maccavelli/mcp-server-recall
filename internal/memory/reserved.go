package memory

import "errors"

// ReservedNamespaceAll is get's every-namespace selector (0016-MADR S21). No
// record may be stored under a domain of this exact name.
const ReservedNamespaceAll = "all"

// ErrReservedNamespace is returned by every write path that is asked to store
// a record under ReservedNamespaceAll.
var ErrReservedNamespace = errors.New(`namespace "all" is reserved as the get selector for every namespace`)

// ValidateDomainName refuses the reserved domain name. The match is exact, as
// every namespace match in the server is (0016-MADR S29).
func ValidateDomainName(domain string) error {
	if domain == ReservedNamespaceAll {
		return ErrReservedNamespace
	}
	return nil
}
