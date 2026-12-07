// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"

	"github.com/RealNerDoe/GoMnom/internal/notify"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func toPushDevice(d storage.PushSubscription) PushDevice {
	out := PushDevice{Id: d.ID, Label: d.Label, CreatedAt: d.CreatedAt, LastSuccessAt: d.LastSuccessAt}
	if d.LastError != "" {
		out.LastError = &d.LastError
	}
	return out
}

func toDelivery(n storage.Notification) Delivery {
	out := Delivery{Id: n.ID, Channel: DeliveryChannel(n.Channel), Event: n.Event, Title: n.Title, Status: DeliveryStatus(n.Status),
		Attempts: n.Attempts, CreatedAt: n.CreatedAt, SentAt: n.SentAt}
	if n.Deferred {
		out.Deferred = &n.Deferred
	}
	if n.Status == storage.NotifyPending {
		out.NextAttemptAt = &n.NextAttemptAt
	}
	if n.LastError != "" {
		out.LastError = &n.LastError
	}
	return out
}

func toMyNotifications(st service.NotificationStatus) MyNotifications {
	out := MyNotifications{EmailEnabled: st.Prefs.EmailEnabled, Email: st.Email, EmailVerifiedAt: st.EmailVerified,
		MailAvailable: st.MailAvailable, PushAvailable: st.PushAvailable, Devices: make([]PushDevice, 0, len(st.Devices)),
		Recent: make([]Delivery, 0, len(st.Recent))}
	if st.Prefs.QuietStart != "" {
		out.QuietHours = &QuietHours{Start: st.Prefs.QuietStart, End: st.Prefs.QuietEnd}
	}
	if st.PushAvailable && st.VAPIDPublic != "" {
		out.VapidPublicKey = &st.VAPIDPublic
	}
	for _, d := range st.Devices {
		out.Devices = append(out.Devices, toPushDevice(d))
	}
	for _, n := range st.Recent {
		out.Recent = append(out.Recent, toDelivery(n))
	}
	return out
}

func (s *apiServer) GetMyNotifications(ctx context.Context, _ GetMyNotificationsRequestObject) (GetMyNotificationsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.deps.Service.MyNotifications(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return GetMyNotifications200JSONResponse(toMyNotifications(st)), nil
}

func (s *apiServer) SetMyNotifications(ctx context.Context, req SetMyNotificationsRequestObject) (SetMyNotificationsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	prefs := storage.NotificationPrefs{EmailEnabled: req.Body.EmailEnabled}
	if q := req.Body.QuietHours; q != nil {
		prefs.QuietStart, prefs.QuietEnd = q.Start, q.End
	}
	st, err := s.deps.Service.SetNotificationPrefs(ctx, p.User.ID, prefs)
	if err != nil {
		return nil, err
	}
	return SetMyNotifications200JSONResponse(toMyNotifications(st)), nil
}

func (s *apiServer) SendTestNotification(ctx context.Context, _ SendTestNotificationRequestObject) (SendTestNotificationResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	n, err := s.deps.Service.SendTestNotification(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return SendTestNotification200JSONResponse{Queued: n}, nil
}

func (s *apiServer) RequestEmailVerification(ctx context.Context, _ RequestEmailVerificationRequestObject) (RequestEmailVerificationResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.RequestEmailVerification(ctx, p.User.ID); err != nil {
		return nil, err
	}
	return RequestEmailVerification204Response{}, nil
}

func (s *apiServer) ConfirmEmail(ctx context.Context, req ConfirmEmailRequestObject) (ConfirmEmailResponseObject, error) {
	if err := s.deps.Service.ConfirmEmail(ctx, req.Body.Token); err != nil {
		return nil, err
	}
	return ConfirmEmail204Response{}, nil
}

func (s *apiServer) AddPushDevice(ctx context.Context, req AddPushDeviceRequestObject) (AddPushDeviceResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	label := ""
	if req.Body.Label != nil {
		label = *req.Body.Label
	}
	d, err := s.deps.Service.AddPushDevice(ctx, p.User.ID, notify.Subscription{Endpoint: req.Body.Endpoint,
		P256dh: req.Body.Keys.P256dh, Auth: req.Body.Keys.Auth}, label)
	if err != nil {
		return nil, err
	}
	return AddPushDevice201JSONResponse(toPushDevice(d)), nil
}

func (s *apiServer) DeletePushDevice(ctx context.Context, req DeletePushDeviceRequestObject) (DeletePushDeviceResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.RemovePushDevice(ctx, p.User.ID, req.DeviceId); err != nil {
		return nil, err
	}
	return DeletePushDevice204Response{}, nil
}

func toHouseholdNotifications(settings service.NotificationSettings, version int64, links bool) HouseholdNotifications {
	out := HouseholdNotifications{Events: map[string]EventSetting{}, Version: version, LinksAvailable: links}
	for k, v := range settings {
		out.Events[k] = EventSetting{Push: v.Push, Email: v.Email, Audience: EventSettingAudience(v.Audience)}
	}
	return out
}

func (s *apiServer) GetHouseholdNotifications(ctx context.Context, req GetHouseholdNotificationsRequestObject) (GetHouseholdNotificationsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	settings, version, err := s.deps.Service.HouseholdNotifications(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	etag := ETag(version)
	return GetHouseholdNotifications200JSONResponse{Body: toHouseholdNotifications(settings, version, s.deps.Service.LinksAvailable()),
		Headers: GetHouseholdNotifications200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) SetHouseholdNotifications(ctx context.Context, req SetHouseholdNotificationsRequestObject) (SetHouseholdNotificationsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	in := service.NotificationSettings{}
	for k, v := range req.Body.Events {
		in[k] = service.EventSetting{Push: v.Push, Email: v.Email, Audience: string(v.Audience)}
	}
	settings, version, err := s.deps.Service.SetHouseholdNotifications(ctx, p.User.ID, req.HouseholdId, precondition(ctx), in)
	if err != nil {
		return nil, err
	}
	etag := ETag(version)
	return SetHouseholdNotifications200JSONResponse{Body: toHouseholdNotifications(settings, version, s.deps.Service.LinksAvailable()),
		Headers: SetHouseholdNotifications200ResponseHeaders{ETag: &etag}}, nil
}
