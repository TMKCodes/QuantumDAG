package utils

import (
	"regexp"
	"strings"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// MLDSAChangeKeyUnavailable is the message prefix used by older daemons that return an untyped error. They
// know ML-DSA-44 only.
const MLDSAChangeKeyUnavailable = "cannot derive the ML-DSA-44 change address"

// legacyStandardMassRefusal matches the two over-mass refusals of daemons that send them without a reason.
var legacyStandardMassRefusal = regexp.MustCompile(`^the (transaction spends \d+ inputs and would have|change of \d+ sompi would take the transaction to) a mass of \d+, over the standard limit of \d+\.`)

const (
	walletErrorDomain       = "qdagwallet"
	changeKeyErrorReason    = "MLDSA44_CHANGE_KEY_UNAVAILABLE"
	standardMassErrorReason = "STANDARD_MASS_EXCEEDED"
)

// MLDSAChangeKeyRPCError attaches the reason send and vote use to stop retrying.
func MLDSAChangeKeyRPCError(err error) error {
	return rpcErrorWithReason(err, changeKeyErrorReason)
}

// StandardMassRPCError marks a send the daemon refused because the coins it selected would exceed the
// standard transaction mass. send and vote return that refusal rather than ask again: it already says
// what to do (consolidate, or send less), and the user decides whether to retry.
func StandardMassRPCError(err error) error {
	return rpcErrorWithReason(err, standardMassErrorReason)
}

func rpcErrorWithReason(err error, reason string) error {
	base := status.New(codes.FailedPrecondition, err.Error())
	withReason, detailErr := base.WithDetails(&errdetails.ErrorInfo{Domain: walletErrorDomain, Reason: reason})
	if detailErr != nil {
		return base.Err()
	}
	return withReason.Err()
}

// IsMLDSAChangeKeyUnavailable identifies the daemon's change-key failure over gRPC.
func IsMLDSAChangeKeyUnavailable(err error) bool {
	rpcStatus, ok := status.FromError(err)
	if !ok {
		return false
	}
	switch rpcStatus.Code() {
	case codes.Unknown:
		// Older daemons return this diagnostic without status details.
		return strings.HasPrefix(rpcStatus.Message(), MLDSAChangeKeyUnavailable+":")
	case codes.FailedPrecondition:
		return hasReason(rpcStatus, changeKeyErrorReason)
	default:
		return false
	}
}

// IsStandardMassExceeded identifies the daemon's over-mass refusal over gRPC.
func IsStandardMassExceeded(err error) bool {
	rpcStatus, ok := status.FromError(err)
	if !ok {
		return false
	}
	switch rpcStatus.Code() {
	case codes.Unknown:
		// Older daemons return this diagnostic without status details.
		return legacyStandardMassRefusal.MatchString(rpcStatus.Message())
	case codes.FailedPrecondition:
		return hasReason(rpcStatus, standardMassErrorReason)
	default:
		return false
	}
}

func hasReason(rpcStatus *status.Status, reason string) bool {
	for _, detail := range rpcStatus.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.Domain == walletErrorDomain && info.Reason == reason {
			return true
		}
	}
	return false
}
