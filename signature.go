package gometawipe

import (
	"crypto/x509/pkix"
	"encoding/asn1"
	"time"
)

var algorithms = map[int64]string{-7: "ES256", -35: "ES384", -36: "ES512", -37: "PS256", -38: "PS384", -39: "PS512", -8: "Ed25519"}

// Read COSE_Sign1 headers independently. None of these values is verified.
func (m *Manifest) signature(v any) {
	parts, _ := v.([]any)
	if len(parts) != 4 {
		return
	}
	raw, _ := parts[0].([]byte)
	protected, _ := decodeCBOR(raw)
	unprotected, _ := parts[1].(map[string]any)
	for _, h := range []any{protected, unprotected} {
		fields, _ := h.(map[string]any)
		if alg, ok := fields["1"].(int64); ok && m.Algorithm == "" {
			m.Algorithm = algorithms[alg]
		}
		for _, key := range []string{"33", "x5chain"} {
			chain := fields[key]
			if list, ok := chain.([]any); ok && len(list) > 0 {
				chain = list[0]
			}
			if der, ok := chain.([]byte); ok && m.Signer == "" && m.SignerOrg == "" {
				m.certificate(der)
			}
		}
	}
	for _, key := range []string{"sigTst", "sigTst2"} {
		tst, _ := unprotected[key].(map[string]any)
		tokens, _ := tst["tstTokens"].([]any)
		for _, item := range tokens {
			token, _ := item.(map[string]any)
			der, _ := token["val"].([]byte)
			if stamp := timestamp(der); stamp != "" {
				m.SignedAt = stamp
				return
			}
		}
	}
}

func (m *Manifest) certificate(der []byte) {
	var cert struct {
		TBS struct {
			Version   int `asn1:"optional,explicit,tag:0"`
			Serial    asn1.RawValue
			Algorithm pkix.AlgorithmIdentifier
			Issuer    pkix.RDNSequence
			Validity  asn1.RawValue
			Subject   pkix.RDNSequence
			PublicKey asn1.RawValue
		}
		Algorithm pkix.AlgorithmIdentifier
		Signature asn1.BitString
	}
	if rest, err := asn1.Unmarshal(der, &cert); err != nil || len(rest) != 0 {
		return
	}
	var subject, issuer pkix.Name
	subject.FillFromRDNSequence(&cert.TBS.Subject)
	issuer.FillFromRDNSequence(&cert.TBS.Issuer)
	m.Signer = subject.CommonName
	if len(subject.Organization) > 0 {
		m.SignerOrg = subject.Organization[0]
	}
	m.Issuer = issuer.CommonName
	if m.Issuer == "" && len(issuer.Organization) > 0 {
		m.Issuer = issuer.Organization[0]
	}
}

// RFC 3161 tokens may be bare CMS ContentInfo or wrapped in TimeStampResp.
func timestamp(der []byte) string {
	type signedToken struct {
		Type   asn1.ObjectIdentifier
		Signed struct {
			Version int
			Digests asn1.RawValue
			Content struct {
				Type asn1.ObjectIdentifier
				Data []byte `asn1:"explicit,tag:0"`
			}
		} `asn1:"explicit,tag:0"`
	}
	var token signedToken
	if rest, err := asn1.Unmarshal(der, &token); err != nil || len(rest) != 0 {
		var response struct {
			Status struct{ Code int }
			Token  signedToken
		}
		if rest, err := asn1.Unmarshal(der, &response); err != nil || len(rest) != 0 {
			return ""
		}
		token = response.Token
	}
	if !token.Type.Equal(asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}) || !token.Signed.Content.Type.Equal(asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 4}) {
		return ""
	}
	var info struct {
		Version int
		Policy  asn1.ObjectIdentifier
		Imprint asn1.RawValue
		Serial  asn1.RawValue
		GenTime time.Time `asn1:"generalized"`
	}
	if rest, err := asn1.Unmarshal(token.Signed.Content.Data, &info); err != nil || len(rest) != 0 {
		return ""
	}
	return info.GenTime.UTC().Format(time.RFC3339Nano)
}
