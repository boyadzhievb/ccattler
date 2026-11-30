// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package security

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// defaultOIDCTokenExpiration is the fallback expiry applied to an OIDC token
// when the JWT does not contain an "exp" claim.
const defaultOIDCTokenExpiration = 1 * time.Hour

// OIDCConfig holds the configuration for OIDC/OAuth2 authentication.
type OIDCConfig struct {
	Issuer       string       // expected token issuer (e.g. "https://accounts.google.com")
	Audience     string       // expected audience claim
	ClaimMapping ClaimMapping // maps JWT claims to CCattler attributes
}

// ClaimMapping defines how JWT claims are mapped to CCattler principals and
// attributes for authorization.
type ClaimMapping struct {
	PrincipalClaim string // JWT claim to use as principal (default: "sub")
	TeamClaim      string // JWT claim to use as team attribute (default: "team")
	RoleClaim      string // JWT claim to use as role attribute (default: "role")
}

// JWTVerificationKeyResolver returns the public key that verifies a JWT whose
// header names keyID ("kid"; "" when absent), or an error to refuse it.
type JWTVerificationKeyResolver interface {
	// VerificationKeyForKeyID returns the verifying key for keyID.
	VerificationKeyForKeyID(keyID string) (*ecdsa.PublicKey, error)
}

// singleVerificationKey verifies every token with one key, whatever its kid:
// the external OIDC provider's first JWKS key.
type singleVerificationKey struct {
	verifyingKey crypto.PublicKey // verifyingKey must be an ECDSA public key.
}

// VerificationKeyForKeyID returns the one key; a non-ECDSA key refuses.
func (singleVerificationKey singleVerificationKey) VerificationKeyForKeyID(string) (*ecdsa.PublicKey, error) {
	ecdsaKey, isECDSA := singleVerificationKey.verifyingKey.(*ecdsa.PublicKey)
	if !isECDSA {
		return nil, fmt.Errorf("oidc: verifying key is not ECDSA")
	}
	return ecdsaKey, nil
}

// OIDCAuthenticator validates JWT tokens and extracts principal identities
// and attributes for use with the RBAC/ABAC authorizers.
type OIDCAuthenticator struct {
	config           OIDCConfig                 // config is the expected issuer, audience and claim mapping.
	verificationKeys JWTVerificationKeyResolver // verificationKeys selects the verifying key by the token's kid.
}

// NewOIDCAuthenticator creates an authenticator that verifies every token
// with one public key (the external OIDC provider's).
func NewOIDCAuthenticator(config OIDCConfig, verifyingKey crypto.PublicKey) *OIDCAuthenticator {
	return NewOIDCAuthenticatorWithKeyResolver(config, singleVerificationKey{verifyingKey: verifyingKey})
}

// NewOIDCAuthenticatorWithKeyResolver creates an authenticator that picks the
// verifying key by the token's kid (the cluster's own key set, M283 D3).
func NewOIDCAuthenticatorWithKeyResolver(config OIDCConfig, verificationKeys JWTVerificationKeyResolver) *OIDCAuthenticator {
	if config.ClaimMapping.PrincipalClaim == "" {
		config.ClaimMapping.PrincipalClaim = "sub"
	}
	return &OIDCAuthenticator{
		config:           config,
		verificationKeys: verificationKeys,
	}
}

// AuthenticationResult contains the identity extracted from a validated JWT or
// other credential. The Principal string is the canonical "kind:name" form;
// PrincipalKind, Groups, and Attributes carry additional identity metadata for
// capability-based authorization.
type AuthenticationResult struct {
	Principal          string        // canonical identity (e.g. "user:alice@example.com", "node:node-1")
	PrincipalKind      PrincipalKind // kind of entity (user, node, service, system)
	Groups             []string      // group memberships from the identity provider
	Attributes         []Attribute   // extracted attributes for ABAC
	ExpiresAt          time.Time     // token expiry
	UserRecordRevision int64         // revision of the user record a cluster-minted user token is bound to; 0 when absent
	AuthMethod         string        // authentication method used (mtls, oidc, local-token, webhook)
}

// Authenticate validates a JWT token and returns the extracted identity. The
// token must be signed with the configured public key, not expired, and have
// the expected issuer and audience claims.
func (authenticator *OIDCAuthenticator) Authenticate(tokenString string) (*AuthenticationResult, error) {
	claimsJSON, err := authenticator.parseAndVerifyJWTSignature(tokenString)
	if err != nil {
		return nil, err
	}

	claims, expiresAt, err := authenticator.extractAndValidateJWTClaims(claimsJSON)
	if err != nil {
		return nil, err
	}

	return authenticator.constructAuthenticationResultFromClaims(claims, expiresAt)
}

// parseAndVerifyJWTSignature splits a JWT into its three parts, checks the
// algorithm is ES256 and verifies the ECDSA signature with the key resolved
// from the header's kid. Returns the raw JSON claims on success.
func (authenticator *OIDCAuthenticator) parseAndVerifyJWTSignature(tokenString string) ([]byte, error) {
	parts := strings.Split(tokenString, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("oidc: invalid token format")
	}

	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("oidc: decode header: %w", err)
	}

	var header struct {
		Algorithm string `json:"alg"` // Algorithm must be ES256.
		Type      string `json:"typ"` // Type is the token type, normally "JWT".
		KeyID     string `json:"kid"` // KeyID selects the verifying key; "" when absent.
	}
	if unmarshalErr := json.Unmarshal(headerJSON, &header); unmarshalErr != nil {
		return nil, fmt.Errorf("oidc: parse header: %w", unmarshalErr)
	}

	if header.Algorithm != "ES256" {
		return nil, fmt.Errorf("oidc: unsupported algorithm %q (only ES256)", header.Algorithm)
	}

	signedPayload := parts[0] + "." + parts[1]
	signatureBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("oidc: decode signature: %w", err)
	}

	ecdsaKey, keyError := authenticator.verificationKeys.VerificationKeyForKeyID(header.KeyID)
	if keyError != nil {
		return nil, keyError
	}

	payloadHash := sha256.Sum256([]byte(signedPayload))
	if !verifyECDSASignature(ecdsaKey, payloadHash[:], signatureBytes) {
		return nil, fmt.Errorf("oidc: invalid signature")
	}

	claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("oidc: decode claims: %w", err)
	}

	return claimsJSON, nil
}

// audienceClaimContains reports whether a token's "aud" claim names
// expectedAudience. RFC 7519 allows one string or a list of strings; any
// other shape names nobody.
func audienceClaimContains(audienceClaim interface{}, expectedAudience string) bool {
	switch typedAudience := audienceClaim.(type) {
	case string:
		return typedAudience == expectedAudience
	case []interface{}:
		for _, listedAudience := range typedAudience {
			if audienceName, isString := listedAudience.(string); isString && audienceName == expectedAudience {
				return true
			}
		}
	}
	return false
}

// extractAndValidateJWTClaims unmarshals the raw JSON claims, validates the
// issuer and audience against the authenticator configuration, and checks the
// token expiry. Returns the claims map and the resolved expiration time.
func (authenticator *OIDCAuthenticator) extractAndValidateJWTClaims(claimsJSON []byte) (map[string]interface{}, time.Time, error) {
	var claims map[string]interface{}
	if err := json.Unmarshal(claimsJSON, &claims); err != nil {
		return nil, time.Time{}, fmt.Errorf("oidc: parse claims: %w", err)
	}

	if issuer, _ := claims["iss"].(string); issuer != authenticator.config.Issuer {
		return nil, time.Time{}, fmt.Errorf("oidc: issuer mismatch: got %q, want %q", issuer, authenticator.config.Issuer)
	}

	if authenticator.config.Audience == "" {
		return nil, time.Time{}, errors.New("oidc: no expected audience configured, refusing every token")
	}
	if !audienceClaimContains(claims["aud"], authenticator.config.Audience) {
		return nil, time.Time{}, fmt.Errorf("oidc: audience mismatch: got %v, want %q", claims["aud"], authenticator.config.Audience)
	}

	expiresAt := time.Now().Add(defaultOIDCTokenExpiration)
	if expFloat, ok := claims["exp"].(float64); ok {
		expiresAt = time.Unix(int64(expFloat), 0)
		if time.Now().After(expiresAt) {
			return nil, time.Time{}, fmt.Errorf("oidc: token expired")
		}
	}

	return claims, expiresAt, nil
}

// constructAuthenticationResultFromClaims builds an AuthenticationResult from
// the validated JWT claims map. It extracts the principal identity from the
// configured principal claim and maps team/role claims to ABAC attributes.
func (authenticator *OIDCAuthenticator) constructAuthenticationResultFromClaims(claims map[string]interface{}, expiresAt time.Time) (*AuthenticationResult, error) {
	principalClaim := authenticator.config.ClaimMapping.PrincipalClaim
	principalValue, _ := claims[principalClaim].(string)
	if principalValue == "" {
		return nil, fmt.Errorf("oidc: missing principal claim %q", principalClaim)
	}
	principal := "user:" + principalValue

	var attributes []Attribute
	if teamClaim := authenticator.config.ClaimMapping.TeamClaim; teamClaim != "" {
		if teamValue, ok := claims[teamClaim].(string); ok && teamValue != "" {
			attributes = append(attributes, Attribute{Key: "team", Value: teamValue})
		}
	}
	if roleClaim := authenticator.config.ClaimMapping.RoleClaim; roleClaim != "" {
		if roleValue, ok := claims[roleClaim].(string); ok && roleValue != "" {
			attributes = append(attributes, Attribute{Key: "role", Value: roleValue})
		}
	}

	var userRecordRevision int64
	if revisionClaim, hasRevision := claims[UserRecordRevisionClaim].(float64); hasRevision {
		userRecordRevision = int64(revisionClaim)
	}
	return &AuthenticationResult{
		Principal:          principal,
		PrincipalKind:      PrincipalKindUser,
		Attributes:         attributes,
		ExpiresAt:          expiresAt,
		UserRecordRevision: userRecordRevision,
		AuthMethod:         "oidc",
	}, nil
}

// verifyECDSASignature verifies an ECDSA signature in the IEEE P1363 format
// used by JWTs (r || s concatenation, not ASN.1 DER).
func verifyECDSASignature(publicKey *ecdsa.PublicKey, hash, signature []byte) bool {
	keySize := publicKey.Curve.Params().BitSize / 8
	if publicKey.Curve.Params().BitSize%8 != 0 {
		keySize++
	}

	if len(signature) != 2*keySize {
		return false
	}

	signatureR := new(big.Int).SetBytes(signature[:keySize])
	signatureS := new(big.Int).SetBytes(signature[keySize:])
	return ecdsa.Verify(publicKey, hash, signatureR, signatureS)
}

// CreateTestJWT creates a signed JWT for testing purposes. Not for production.
func CreateTestJWT(privateKey *ecdsa.PrivateKey, claims map[string]interface{}) (string, error) {
	header := map[string]string{"alg": "ES256", "typ": "JWT"}
	headerJSON, _ := json.Marshal(header)
	headerEncoded := base64.RawURLEncoding.EncodeToString(headerJSON)

	claimsJSON, _ := json.Marshal(claims)
	claimsEncoded := base64.RawURLEncoding.EncodeToString(claimsJSON)

	signedPayload := headerEncoded + "." + claimsEncoded
	payloadHash := sha256.Sum256([]byte(signedPayload))

	r, s, err := ecdsa.Sign(rand.Reader, privateKey, payloadHash[:])
	if err != nil {
		return "", fmt.Errorf("sign: %w", err)
	}

	keySize := privateKey.Curve.Params().BitSize / 8
	if privateKey.Curve.Params().BitSize%8 != 0 {
		keySize++
	}

	rBytes := r.Bytes()
	sBytes := s.Bytes()
	signatureBytes := make([]byte, 2*keySize)
	copy(signatureBytes[keySize-len(rBytes):keySize], rBytes)
	copy(signatureBytes[2*keySize-len(sBytes):], sBytes)

	signatureEncoded := base64.RawURLEncoding.EncodeToString(signatureBytes)
	return signedPayload + "." + signatureEncoded, nil
}

// GenerateOIDCKeyPair generates an ECDSA P-256 key pair for OIDC testing.
func GenerateOIDCKeyPair() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}
