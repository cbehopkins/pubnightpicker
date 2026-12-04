package pushdiagnostic

import (
	"context"
	"errors"

	"last_orders/internal/lastorders/components/notificationprofile"
	"last_orders/internal/lastorders/plugins/push"
)

type Profiles interface {
	GetEligiblePushEndpoints(context.Context, notificationprofile.Selector) ([]notificationprofile.Endpoint, error)
}

type Provider interface {
	SendDiagnostic(context.Context, string, string, []notificationprofile.Endpoint) (push.DiagnosticOutcome, error)
}

type Service struct {
	Profiles Profiles
	Provider Provider
}

func (service Service) SendDiagnostic(ctx context.Context, userID, requestID string) (Outcome, error) {
	if userID == "" || requestID == "" || service.Profiles == nil || service.Provider == nil {
		return "", errors.New("push diagnostic service is unavailable")
	}
	endpoints, err := service.Profiles.GetEligiblePushEndpoints(ctx, notificationprofile.Selector{
		Kind: notificationprofile.KindDiagnostic, UserIDs: []string{userID},
	})
	if err != nil {
		return "", errors.New("push diagnostic endpoint selection failed")
	}
	outcome, err := service.Provider.SendDiagnostic(ctx, userID, requestID, endpoints)
	if err != nil {
		return "", err
	}
	switch outcome {
	case push.DiagnosticAccepted, push.DiagnosticSuppressed, push.DiagnosticNoEndpoints:
		return Outcome(outcome), nil
	default:
		return "", errors.New("push diagnostic provider returned an unknown outcome")
	}
}
