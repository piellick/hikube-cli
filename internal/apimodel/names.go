package apimodel

import (
	"strings"
	"unicode"
)

// productNames holds brand spellings whose inner capitals are not word
// boundaries: "MariaDB" is one word, not "maria-db".
var productNames = strings.NewReplacer(
	"MariaDB", "Mariadb",
	"MongoDB", "Mongodb",
	"RabbitMQ", "Rabbitmq",
)

// Kebab converts a camelCase or PascalCase API identifier into the
// lower-case, dash-separated form used on the command line:
//
//	instanceType           -> instance-type
//	ListVPCs               -> list-vpcs
//	publicIpv4             -> public-ipv4
//	RotateUserCredentials  -> rotate-user-credentials
func Kebab(s string) string {
	rs := []rune(productNames.Replace(s))
	var b strings.Builder
	for i, r := range rs {
		if r == '_' || r == ' ' {
			b.WriteByte('-')
			continue
		}
		if !unicode.IsUpper(r) {
			b.WriteRune(r)
			continue
		}
		if i > 0 && startsWord(rs, i) {
			b.WriteByte('-')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// startsWord reports whether the upper-case rune at index i begins a new word.
func startsWord(rs []rune, i int) bool {
	prev := rs[i-1]
	if prev == '_' || prev == ' ' {
		return false // the separator already became a dash
	}
	if unicode.IsLower(prev) || unicode.IsDigit(prev) {
		return true // fooBar, ipv4Address
	}
	if !unicode.IsUpper(prev) || i+1 >= len(rs) || !unicode.IsLower(rs[i+1]) {
		return false // inside an acronym: VPC
	}
	// An acronym followed by a word (DBCluster -> db-cluster), unless the
	// lower-case rune is only a plural "s" (VPCs -> vpcs).
	if rs[i+1] == 's' && (i+2 == len(rs) || unicode.IsUpper(rs[i+2])) {
		return false
	}
	return true
}

// stripQualifier removes the service noun from an operation name when it only
// qualifies another word: ListKubernetesClusters -> ListClusters. A noun that
// ends the name, or that is merely a prefix of a longer word (Gpu in ListGpus),
// is left alone.
func stripQualifier(opName, noun string) string {
	if noun == "" {
		return opName
	}
	idx := strings.Index(opName, noun)
	if idx <= 0 {
		return opName
	}
	rest := opName[idx+len(noun):]
	if rest == "" || !unicode.IsUpper([]rune(rest)[0]) {
		return opName
	}
	return opName[:idx] + rest
}

// acronyms are written in capitals in generated documentation.
var acronyms = map[string]string{"vpc": "VPC", "gpu": "GPU", "vm": "VM", "ip": "IP"}

// pathParamDoc describes a path parameter from the collection it selects an
// element of, for API documents that leave path parameters undocumented:
//
//	/clusters/{name}            -> The name of the cluster.
//	/vpcs/{vpcName}/subnets     -> The name of the VPC.
//	/things/{thingId}           -> The ID of the thing.
//
// It returns "" when the parameter does not follow a collection, or is
// neither a name nor an identifier.
func pathParamDoc(path, param string) string {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	collection := ""
	for i, seg := range segments {
		if seg == "{"+param+"}" && i > 0 && !strings.HasPrefix(segments[i-1], "{") {
			collection = segments[i-1]
			break
		}
	}
	if collection == "" {
		return ""
	}
	var what string
	switch lower := strings.ToLower(param); {
	case strings.HasSuffix(lower, "name"):
		what = "name"
	case strings.HasSuffix(lower, "id"):
		what = "ID"
	default:
		return ""
	}
	words := strings.Split(Kebab(collection), "-")
	last := len(words) - 1
	words[last] = singular(words[last])
	for i, w := range words {
		if upper, ok := acronyms[w]; ok {
			words[i] = upper
		}
	}
	return "The " + what + " of the " + strings.Join(words, " ") + "."
}

// singular turns the plural of a collection name into its singular.
func singular(word string) string {
	switch {
	case strings.HasSuffix(word, "ies") && len(word) > 3:
		return word[:len(word)-3] + "y"
	case strings.HasSuffix(word, "sses"), strings.HasSuffix(word, "xes"), strings.HasSuffix(word, "ches"), strings.HasSuffix(word, "shes"):
		return word[:len(word)-2]
	case strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss") && len(word) > 1:
		return word[:len(word)-1]
	}
	return word
}
