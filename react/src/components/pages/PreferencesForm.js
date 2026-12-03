import { Form as RouterForm, useNavigate, useNavigation } from "react-router-dom";
import { requestLastOrders } from "../../utils/lastOrdersApi";
import { useSelector } from "react-redux";
import { useEffect, useState } from "react";
import { Card, Col, Form, Row } from "react-bootstrap";
import Button from "../UI/Button";
import useWebPushSettings from "../../hooks/useWebPushSettings";
import { normalizeArrivalTime } from "../../utils/arrivalTime";
import { notifyError } from "../../utils/notify";

// Shared by the self-service preferences route action and the admin "edit for another user" modal.
export async function savePreferences({ uid, formData, currentPhotoUrl, providerPhotoUrl, customPhotoUrl }) {
  const avatarUrl = formData.get("avatar");
  const providerUrl = providerPhotoUrl ?? currentPhotoUrl ?? "";
  const existingCustomUrl = customPhotoUrl || "";
  const defaultAvatar = avatarUrl === "" || avatarUrl === providerUrl;

  const privateData = {
    notificationEmail: formData.get("email"),
    notificationEmailEnabled: Boolean(formData.get("emailme")),
    openPollEmailEnabled: Boolean(formData.get("open_poll_email")),
    defaultArrivalTime: normalizeArrivalTime(formData.get("default_arrival_time")),
    pushPreferences: formData.get("push_prefs_visible")
      ? {
        pollOpens: Boolean(formData.get("push_poll_opens")),
        pollCompletes: Boolean(formData.get("push_poll_completes")),
        globalChat: Boolean(formData.get("push_global_chat")),
        eventChat: Boolean(formData.get("push_event_chat")),
      }
      : undefined,
  };

  const publicData = {
    name: formData.get("name"),
    photoUrl: providerUrl,
    customPhotoUrl: defaultAvatar ? "" : (avatarUrl || existingCustomUrl),
    votesVisible: Boolean(formData.get("votes_visible")),
  };

  const dropUndefined = (obj) =>
    Object.fromEntries(Object.entries(obj).filter(([, value]) => value !== undefined));

  try {
    const cleanedPrivate = dropUndefined(privateData);
    if (Object.keys(cleanedPrivate).length > 0) {
      await requestLastOrders(`/api/users/${encodeURIComponent(uid)}/private-profile`, {
        method: "PATCH",
        body: cleanedPrivate,
      });
    }

    const cleanedPublic = dropUndefined(publicData);
    if (Object.keys(cleanedPublic).length > 0) {
      await requestLastOrders(`/api/users/${encodeURIComponent(uid)}/public-profile`, {
        method: "PATCH",
        body: cleanedPublic,
      });
    }
    return true;
  } catch (err) {
    console.error("[Preferences save error]", err?.code, err?.message, err);
    notifyError(`[${err?.code ?? "unknown"}] ${err?.message}`);
    return false;
  }
}

function normalizePushPreferences(pushPreferences) {
  return {
    pollOpens: pushPreferences?.pollOpens !== false,
    pollCompletes: pushPreferences?.pollCompletes !== false,
    globalChat: pushPreferences?.globalChat === true,
    eventChat: pushPreferences?.eventChat === true,
  };
}

function PushPreferenceChecks({ pushPreferences, heading }) {
  const [formPreferences, setFormPreferences] = useState(
    normalizePushPreferences(pushPreferences)
  );

  useEffect(() => {
    setFormPreferences(normalizePushPreferences(pushPreferences));
  }, [pushPreferences]);

  return (
    <div className="d-flex flex-column gap-1 mt-1">
      <input type="hidden" name="push_prefs_visible" value="1" />
      <p className="mb-1 small fw-semibold">{heading}</p>
      <Form.Check
        id="push_poll_opens"
        type="checkbox"
        name="push_poll_opens"
        checked={formPreferences.pollOpens}
        onChange={(event) => setFormPreferences((prev) => ({ ...prev, pollOpens: event.target.checked }))}
        label="A poll opens"
      />
      <Form.Check
        id="push_poll_completes"
        type="checkbox"
        name="push_poll_completes"
        checked={formPreferences.pollCompletes}
        onChange={(event) => setFormPreferences((prev) => ({ ...prev, pollCompletes: event.target.checked }))}
        label="A poll completes"
      />
      <Form.Check
        id="push_global_chat"
        type="checkbox"
        name="push_global_chat"
        checked={formPreferences.globalChat}
        onChange={(event) => setFormPreferences((prev) => ({ ...prev, globalChat: event.target.checked }))}
        label="A message is sent in global chat"
      />
      <Form.Check
        id="push_event_chat"
        type="checkbox"
        name="push_event_chat"
        checked={formPreferences.eventChat}
        onChange={(event) => setFormPreferences((prev) => ({ ...prev, eventChat: event.target.checked }))}
        label="A message is sent in a Meet chat I am attending"
      />
    </div>
  );
}

// Admin editing another user: their subscription lives on their own device, so only the
// per-Meet choices are editable here.
export function AdminPushPreferences({ initialEnabled, pushPreferences }) {
  return (
    <Col xs={12}>
      <Card>
        <Card.Body>
          <div className="d-flex flex-column gap-2">
            <div>
              <h3 className="h5 mb-1">Web Push Notifications</h3>
              <p className="mb-0 text-body-secondary">
                Push is {initialEnabled ? "enabled" : "not enabled"} for this user. Enabling or
                disabling push can only be done by them, on their own device.
              </p>
            </div>
            <PushPreferenceChecks pushPreferences={pushPreferences} heading="Notify this user when:" />
          </div>
        </Card.Body>
      </Card>
    </Col>
  );
}

export function PushPreferences({ uid, initialEnabled, pushPreferences }) {
  const {
    busy,
    checking,
    disable,
    enable,
    enabled,
    error,
    featureEnabled,
    permission,
    supported,
  } = useWebPushSettings(uid, initialEnabled);

  if (!featureEnabled) {
    return null;
  }

  const permissionLabel =
    permission === "granted"
      ? "Granted"
      : permission === "denied"
        ? "Denied"
        : permission === "default"
          ? "Not requested"
          : "Unsupported";

  return (
    <Col xs={12}>
      <Card>
        <Card.Body>
          <div className="d-flex flex-column gap-2">
            <div>
              <h3 className="h5 mb-1">Web Push Notifications</h3>
              <p className="mb-0 text-body-secondary">
                Receive browser notifications for the events you care about.
              </p>
            </div>
            <div className="small text-body-secondary">
              Status: {checking ? "Checking..." : enabled ? "Enabled" : "Disabled"} | Permission: {permissionLabel}
            </div>
            {!supported && (
              <div className="text-danger small">
                This browser does not support web push notifications.
              </div>
            )}
            {error && <div className="text-danger small">{error}</div>}
            <div className="d-flex gap-2">
              <Button
                type="button"
                onClick={() => {
                  void enable();
                }}
                disabled={busy || checking || !supported || enabled}
              >
                {busy && !enabled ? "Enabling..." : "Enable Push"}
              </Button>
              <Button
                type="button"
                variant="secondary"
                onClick={() => {
                  void disable();
                }}
                disabled={busy || checking || !supported || !enabled}
              >
                {busy && enabled ? "Disabling..." : "Disable Push"}
              </Button>
            </div>
            {enabled && (
              <PushPreferenceChecks pushPreferences={pushPreferences} heading="Notify me when:" />
            )}
          </div>
        </Card.Body>
      </Card>
    </Col>
  );
}

function PreferencesForm({ method, uid: targetUid, isAdminEditing = false, onCancel }) {
  const authUid = useSelector((state) => state.auth.uid);
  const loggedIn = useSelector((state) => state.auth.loggedIn);
  const authPhotoUrl = useSelector((state) => state.auth.photoUrl);
  const uid = targetUid || authUid;
  const [currUserDoc, setCurrUserDoc] = useState({});
  const [publicUserDoc, setPublicUserDoc] = useState({});
  const [formValues, setFormValues] = useState({
    name: "",
    avatar: isAdminEditing ? "" : authPhotoUrl || "",
    notificationEmailEnabled: false,
    notificationEmail: "",
    votesVisible: true,
    openPollEmailEnabled: false,
    defaultArrivalTime: normalizeArrivalTime(),
  });
  const [isSavingForUser, setIsSavingForUser] = useState(false);

  useEffect(() => {
    if (!loggedIn || !uid) {
      setCurrUserDoc({});
      setPublicUserDoc({});
      setFormValues({
        name: "",
        avatar: isAdminEditing ? "" : authPhotoUrl || "",
        notificationEmailEnabled: false,
        notificationEmail: "",
        votesVisible: true,
        openPollEmailEnabled: false,
        defaultArrivalTime: normalizeArrivalTime(),
      });
      return;
    }

    const loadProfiles = async () => {
      const loadProfile = async (path) => {
        try {
          return await requestLastOrders(path, { method: "GET" });
        } catch (err) {
          if (err?.status === 404) {
            return {};
          }
          console.error("Failed to load preferences profile", err);
          notifyError(err?.message || "Unable to load preferences.");
          return {};
        }
      };

      const [privateData, publicData] = await Promise.all([
        loadProfile(`/api/users/${encodeURIComponent(uid)}/private-profile`),
        loadProfile(`/api/users/${encodeURIComponent(uid)}/public-profile`),
      ]);
      setCurrUserDoc(privateData);
      setPublicUserDoc(publicData);
      setFormValues({
        name: publicData?.name || "",
        avatar: publicData?.customPhotoUrl || publicData?.photoUrl
          || (isAdminEditing ? "" : authPhotoUrl || ""),
        notificationEmailEnabled: privateData?.notificationEmailEnabled === true,
        notificationEmail: privateData?.notificationEmail || privateData?.email || "",
        votesVisible: publicData?.votesVisible !== false,
        openPollEmailEnabled: privateData?.openPollEmailEnabled === true,
        defaultArrivalTime: normalizeArrivalTime(privateData?.defaultArrivalTime),
      });
    };

    loadProfiles();
  }, [authPhotoUrl, isAdminEditing, loggedIn, uid]);

  const webPushEnabled = loggedIn ? currUserDoc?.webPushEnabled === true : false;
  const pushPreferences = loggedIn ? currUserDoc?.pushPreferences ?? null : null;
  const providerPhotoUrl = publicUserDoc?.photoUrl
    ?? (isAdminEditing ? "" : authPhotoUrl);
  const customPhotoUrl = publicUserDoc?.customPhotoUrl || "";
  const navigate = useNavigate();
  const navigation = useNavigation();

  const isSubmitting = navigation.state === "submitting" || isSavingForUser;

  function cancelHandler() {
    if (onCancel) {
      onCancel();
      return;
    }
    navigate("..");
  }

  async function adminSubmitHandler(event) {
    event.preventDefault();
    const formData = new FormData(event.currentTarget);
    setIsSavingForUser(true);
    const saved = await savePreferences({ uid, formData, providerPhotoUrl, customPhotoUrl });
    setIsSavingForUser(false);
    if (saved && onCancel) {
      onCancel();
    }
  }

  const FormElement = isAdminEditing ? "form" : RouterForm;
  const formProps = isAdminEditing ? { onSubmit: adminSubmitHandler } : { method };

  return (
    <FormElement {...formProps}>
      <Card>
        <Card.Body className="text-body">
          <Row className="g-3">
            <Col xs={12}>
              <Form.Group>
                <Form.Label htmlFor="name">My Preferred Name</Form.Label>
                <Form.Control
                  id="name"
                  name="name"
                  type="text"
                  value={formValues.name}
                  onChange={(event) => setFormValues((values) => ({ ...values, name: event.target.value }))}
                  title="My preferred name"
                  autoComplete="name"
                />
              </Form.Group>
            </Col>

            <Col xs={12}>
              <Form.Group>
                <Form.Label htmlFor="avatar">Chat Avatar</Form.Label>
                {formValues.avatar && (
                  <div className="mb-2">
                    <img
                      className="chat-bubble__left"
                      src={formValues.avatar}
                      alt="user avatar"
                      referrerPolicy="no-referrer"
                    />
                  </div>
                )}
                <Form.Control
                  id="avatar"
                  name="avatar"
                  type="text"
                  value={formValues.avatar}
                  onChange={(event) => setFormValues((values) => ({ ...values, avatar: event.target.value }))}
                  title="URL to avatar"
                  autoComplete="photo"
                />
              </Form.Group>
            </Col>

            <Col xs={12}>
              <p className="mb-1">Would you like this app to email you directly?</p>
              <Form.Check
                id="emailme"
                type="checkbox"
                name="emailme"
                checked={formValues.notificationEmailEnabled}
                onChange={(event) => setFormValues((values) => ({
                  ...values,
                  notificationEmailEnabled: event.target.checked,
                }))}
                label="Email Me"
              />
            </Col>

            <Col xs={12}>
              <Form.Group>
                <Form.Label htmlFor="email">Email Address</Form.Label>
                <Form.Control
                  id="email"
                  type="text"
                  name="email"
                  title="The email address to use"
                  value={formValues.notificationEmail}
                  onChange={(event) => setFormValues((values) => ({
                    ...values,
                    notificationEmail: event.target.value,
                  }))}
                  autoComplete="email"
                />
              </Form.Group>
            </Col>

            <Col xs={12}>
              <Form.Check
                id="votes_visible"
                type="checkbox"
                name="votes_visible"
                checked={formValues.votesVisible}
                onChange={(event) => setFormValues((values) => ({
                  ...values,
                  votesVisible: event.target.checked,
                }))}
                label="Votes Visible to Known Users"
              />
            </Col>

            <Col xs={12}>
              <Form.Check
                id="open_poll_email"
                type="checkbox"
                name="open_poll_email"
                checked={formValues.openPollEmailEnabled}
                onChange={(event) => setFormValues((values) => ({
                  ...values,
                  openPollEmailEnabled: event.target.checked,
                }))}
                label="Email me when a poll opens"
              />
            </Col>

            <Col xs={12}>
              <Form.Group>
                <Form.Label htmlFor="default_arrival_time">Default arrival time (ETA)</Form.Label>
                <Form.Control
                  id="default_arrival_time"
                  type="time"
                  name="default_arrival_time"
                  value={formValues.defaultArrivalTime}
                  onChange={(event) => setFormValues((values) => ({
                    ...values,
                    defaultArrivalTime: event.target.value,
                  }))}
                  title="Default time to prefill when adding ETA"
                />
              </Form.Group>
            </Col>

            {isAdminEditing ? (
              <AdminPushPreferences initialEnabled={webPushEnabled} pushPreferences={pushPreferences} />
            ) : (
              <PushPreferences uid={uid} initialEnabled={webPushEnabled} pushPreferences={pushPreferences} />
            )}

            <Col xs={12} className="d-flex gap-2">
              <Button type="button" variant="secondary" onClick={cancelHandler} disabled={isSubmitting}>
                Cancel
              </Button>
              <Button type="submit" disabled={isSubmitting}>
                {isSubmitting ? "Submitting..." : "Save"}
              </Button>
            </Col>
          </Row>
        </Card.Body>
      </Card>
    </FormElement>
  );
}

export default PreferencesForm;
