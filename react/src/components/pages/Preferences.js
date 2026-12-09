import PreferencesForm, { savePreferences } from "./PreferencesForm";
import { NavLink, redirect, useNavigate } from "react-router-dom";
import { useState, useEffect, useMemo } from "react"
import { useSelector } from "react-redux";
import { store } from "../../store";
import {
  reauthenticatePasswordUser,
  requestLoginEmailChange,
} from "../../firebase";
import TextModal from "../UI/TextModal";
import ConfirmModal from "../UI/ConfirmModal";
import Button from "../UI/Button";
import {
  getAuth, updatePassword,
} from "firebase/auth";
import { useAuthState } from "react-firebase-hooks/auth";
import styles from "./Preferences.module.css";
import { notifyInfo } from "../../utils/notify";
import { Alert, Card, Form } from "react-bootstrap";
import {
  applyThemeMode,
  getStoredThemeMode,
  setStoredThemeMode,
  subscribeToSystemThemeChanges,
} from "../../utils/themeMode";
import useDeleteMyAccount from "../../hooks/useDeleteMyAccount";
import useTestEmailRequest from "../../hooks/useTestEmailRequest";
import EmailHistoryPanel from "../UI/EmailHistoryPanel";

const TEST_EMAIL_TIMEOUT_MS = 60000;

const TEST_EMAIL_BUTTON_TEXT = {
  sending: "Sending...",
  sent: "Test Email Sent",
};

function TestEmailPanel({ uid }) {
  const { status, sendTestEmail } = useTestEmailRequest(uid, TEST_EMAIL_TIMEOUT_MS);

  return (
    <Card>
      <Card.Body>
        <h2 className="h5 mb-2">Test Email</h2>
        <p className="mb-3 text-body-secondary">
          Send a test email to the address configured on your account.
        </p>
        <button
          type="button"
          className="btn btn-outline-secondary"
          onClick={sendTestEmail}
          disabled={status === "sending" || status === "pending"}
        >
          {TEST_EMAIL_BUTTON_TEXT[status] ?? "Send Test Email"}
        </button>
        {status === "timeout" && (
          <p className="small text-danger mt-2 mb-0">
            {`No response from Last Orders after ${TEST_EMAIL_TIMEOUT_MS / 1000}s. Reload this page to recover the request.`}
          </p>
        )}
        {status === "unavailable" && (
          <p className="small text-danger mt-2 mb-0">Last Orders is unavailable. Please retry.</p>
        )}
        {status === "accepted" && (
          <p className="small text-success mt-2 mb-0">The provider accepted the test email submission.</p>
        )}
        {status === "suppressed" && (
          <p className="small text-warning mt-2 mb-0">The test email was suppressed by notification settings or dummy handling.</p>
        )}
        {status === "missing_address" && (
          <p className="small text-danger mt-2 mb-0">No email address is configured on your account.</p>
        )}
        {status === "rate_limited" && (
          <p className="small text-warning mt-2 mb-0">The test-email limit is temporarily exhausted.</p>
        )}
        {status === "refused" && (
          <p className="small text-danger mt-2 mb-0">The provider definitively refused the submission.</p>
        )}
        {status === "failed" && (
          <p className="small text-danger mt-2 mb-0">The test email failed delivery definitively.</p>
        )}
        {status === "unknown" && (
          <p className="small text-warning mt-2 mb-0">The provider outcome could not be confirmed.</p>
        )}
        {status === "error" && (
          <p className="small text-danger mt-2 mb-0">Unable to request a test email.</p>
        )}
      </Card.Body>
    </Card>
  );
}

function formatRoleName(roleName) {
  return roleName
    .split(/(?=[A-Z])/)
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
    .join(" ")
}

function MyRoles() {
  const roles = useSelector((state) => state.auth.roles)

  const rolesList = useMemo(() => {
    if (!roles) return []
    return Object.entries(roles)
      .filter(([, value]) => value === true)
      .map(([roleName]) => roleName)
      .sort()
  }, [roles])

  return (
    <div className={styles.rolesSection}>
      <h3>Your Roles</h3>
      {rolesList.length > 0 ? (
        <table className={styles.rolesTable}>
          <thead>
            <tr>
              <th>Role</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            {rolesList.map((roleName) => (
              <tr key={roleName}>
                <td className={styles.roleName}>{formatRoleName(roleName)}</td>
                <td className={styles.status}>
                  <span className={styles.badge}>✓ Active</span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        <p className={styles.noRoles}>You don't have any special roles yet.</p>
      )}
    </div>
  )
}

function ChangeMyPassword() {
  const [showPasswordChange, setShowPasswordChange] = useState(false);
  const [doReauthenticate, setDoReauthenticate] = useState(""); // Preserve the attempted new password here until we have reauthenticated
  const [errorString, setErrorString] = useState("")
  const auth = getAuth();
  const user = auth.currentUser;
  const passwordChangeHandler = async (event, ref) => {
    event.preventDefault()
    const passwordValue = ref.current.value
    if (!passwordValue) {
      setErrorString("Cannot have blank password")
      setShowPasswordChange(false)
      return
    }
    // Change the password here
    try {
      await updatePassword(user, passwordValue)
    } catch (error) {
      if (error?.code === "auth/requires-recent-login") {
        setDoReauthenticate(passwordValue)
      } else {
        setErrorString(error?.message || "Could not change password")
      }
    }
    setShowPasswordChange(false)
  }
  const reauthenticateHandler = async (event, ref) => {
    event.preventDefault()
    const passwordValue = ref.current.value
    if (!passwordValue) {
      setErrorString("Cannot have blank password")
      setShowPasswordChange(false)
      return
    }
    const reauthResult = await reauthenticatePasswordUser(passwordValue)
    if (!reauthResult.ok) {
      setErrorString(reauthResult.message)
      return
    }

    try {
      // doReauthenticate contains the new password set in the previous dialog box
      await updatePassword(user, doReauthenticate)
    } catch (error) {
      setErrorString(error?.message || "Could not change password")
      return
    }

    setDoReauthenticate("")
  }
  return <>
    {errorString && <ConfirmModal
      title="Error in preferences change"
      detail={errorString}
      confirm_text="Ok"
      on_confirm={() => setErrorString("")}
      confirm_only={true}
    />}
    <Button type="button" variant="secondary" onClick={() => { setShowPasswordChange(true) }}>
      Change Password
    </Button>
    {showPasswordChange && <TextModal
      title="Change Password"
      detail="New Password"
      input_type="password"
      name="password"
      confirm_text="Change It"
      cancel_text="Abort!"
      on_confirm={passwordChangeHandler}
      on_cancel={() => { setShowPasswordChange(false) }}
    />}
    {doReauthenticate && <TextModal
      title="Reauthenticate"
      detail="Reauthentication needed. Please re-enter your old password"
      input_type="password"
      name="password"
      confirm_text="submit"
      cancel_text="Abort!"
      on_confirm={reauthenticateHandler}
      on_cancel={() => { setDoReauthenticate("") }}
    />}
  </>
}

function ChangeMyLoginEmail() {
  const [showEmailChange, setShowEmailChange] = useState(false);
  const [showReauthenticate, setShowReauthenticate] = useState(false);
  const [pendingEmail, setPendingEmail] = useState("");
  const [errorString, setErrorString] = useState("")

  const emailChangeHandler = async (event, ref) => {
    event.preventDefault()

    const requestedEmail = String(ref.current.value || "").trim()
    if (!requestedEmail) {
      setErrorString("Cannot have blank email")
      setShowEmailChange(false)
      return
    }

    const changeResult = await requestLoginEmailChange(requestedEmail)
    if (changeResult.ok) {
      setPendingEmail("")
      setShowEmailChange(false)
      setShowReauthenticate(false)
      notifyInfo("Verification email sent. Confirm it to finish updating your login email.")
      return
    }

    if (changeResult.requiresRecentLogin) {
      setPendingEmail(changeResult.email || requestedEmail)
      setShowEmailChange(false)
      setShowReauthenticate(true)
      return
    }

    setErrorString(changeResult.message || "Could not start login email change")
    setShowEmailChange(false)
  }

  const reauthenticateHandler = async (event, ref) => {
    event.preventDefault()
    const passwordValue = String(ref.current.value || "")

    const reauthResult = await reauthenticatePasswordUser(passwordValue)
    if (!reauthResult.ok) {
      setErrorString(reauthResult.message)
      return
    }

    const changeResult = await requestLoginEmailChange(pendingEmail)
    if (changeResult.ok) {
      setPendingEmail("")
      setShowReauthenticate(false)
      notifyInfo("Verification email sent. Confirm it to finish updating your login email.")
      return
    }

    setErrorString(changeResult.message || "Could not start login email change")
  }

  return <>
    {errorString && <ConfirmModal
      title="Error in preferences change"
      detail={errorString}
      confirm_text="Ok"
      on_confirm={() => setErrorString("")}
      confirm_only={true}
    />}
    <Button type="button" variant="secondary" onClick={() => setShowEmailChange(true)}>
      Change Login Email
    </Button>
    {showEmailChange && <TextModal
      title="Change Login Email"
      detail="New login email"
      input_type="email"
      name="login_email"
      confirm_text="Send Verification"
      cancel_text="Abort!"
      on_confirm={emailChangeHandler}
      on_cancel={() => setShowEmailChange(false)}
    />}
    {showReauthenticate && <TextModal
      title="Reauthenticate"
      detail="Reauthentication needed. Please re-enter your current password"
      input_type="password"
      name="password"
      confirm_text="submit"
      cancel_text="Abort!"
      on_confirm={reauthenticateHandler}
      on_cancel={() => {
        setPendingEmail("")
        setShowReauthenticate(false)
      }}
    />}
  </>
}

function DeleteMyAccount() {
  const {
    confirmLabel,
    showDeleteConfirm,
    showTypedConfirm,
    showReauth,
    isDeleting,
    isExporting,
    errorString,
    deleteProgress,
    requestDelete,
    cancelDelete,
    confirmDeleteStepOne,
    cancelTypedConfirm,
    typedConfirmHandler,
    reauthenticateAndDelete,
    cancelReauth,
    exportMyData,
    clearError,
  } = useDeleteMyAccount();

  return (
    <Card>
      <Card.Body>
        <h3 className="h5 mb-2 text-danger">Delete My Account</h3>
        <p className="mb-3 text-body-secondary">
          This permanently removes your profile and preferences. Your chat messages are anonymized and message text is replaced with {"{user deleted}"}.
        </p>
        {isDeleting && deleteProgress && (
          <Alert variant="warning" className="mb-3 py-2">
            {deleteProgress}
          </Alert>
        )}
        <div className="d-flex flex-wrap gap-2">
          <Button type="button" variant="secondary" onClick={exportMyData} disabled={isExporting || isDeleting}>
            {isExporting ? "Preparing export..." : "Export My Data First"}
          </Button>
          <Button type="button" variant="danger" onClick={requestDelete} disabled={isDeleting || isExporting}>
            {isDeleting ? "Deleting account..." : "Delete My Account"}
          </Button>
        </div>
      </Card.Body>

      {showDeleteConfirm && (
        <ConfirmModal
          title="Delete your account?"
          detail="This action is permanent. You can export your data first if needed."
          confirm_text="Continue"
          cancel_text="Cancel"
          on_confirm={confirmDeleteStepOne}
          on_cancel={cancelDelete}
        />
      )}

      {showTypedConfirm && (
        <TextModal
          title="Confirm account deletion"
          detail={`Type ${confirmLabel} to confirm.`}
          name="delete_account_confirm"
          confirm_text="Delete Account"
          cancel_text="Cancel"
          on_confirm={typedConfirmHandler}
          on_cancel={cancelTypedConfirm}
        />
      )}

      {showReauth && (
        <TextModal
          title="Reauthenticate"
          detail="Please re-enter your password to continue deletion"
          input_type="password"
          name="delete_account_password"
          confirm_text="Verify and Delete"
          cancel_text="Cancel"
          on_confirm={reauthenticateAndDelete}
          on_cancel={cancelReauth}
        />
      )}

      {errorString && (
        <ConfirmModal
          title="Account deletion error"
          detail={errorString}
          confirm_text="Ok"
          confirm_only={true}
          on_confirm={clearError}
        />
      )}
    </Card>
  );
}

function Preferences() {
  const auth = getAuth();
  const navigate = useNavigate();
  const [user, loading] = useAuthState(auth);
  const [themeMode, setThemeMode] = useState(getStoredThemeMode);

  useEffect(() => {
    if (loading) {
      // maybe trigger a loading screen
      return;
    }
    if (!user) navigate("/");
  }, [user, loading, navigate]);

  useEffect(() => {
    applyThemeMode(themeMode);

    if (themeMode !== "auto") {
      return undefined;
    }

    const handleChange = () => applyThemeMode("auto");
    return subscribeToSystemThemeChanges(handleChange);
  }, [themeMode]);

  const handleThemeModeChange = (event) => {
    const nextMode = event.target.value;
    setThemeMode(nextMode);
    setStoredThemeMode(nextMode);
  };

  // FIXME, this feels hacky!
  const isPassword = !loading && user && auth && (auth.currentUser.providerData[0].providerId === "password")
  return <div className="container py-3 d-flex flex-column gap-3" style={{ minHeight: "100vh" }}>
    <Card>
      <Card.Body>
        <Form.Group controlId="theme_mode">
          <Form.Label className="fw-semibold">Theme</Form.Label>
          <Form.Select value={themeMode} onChange={handleThemeModeChange}>
            <option value="dark">Dark</option>
            <option value="light">Light</option>
            <option value="auto">Auto (match system)</option>
          </Form.Select>
          <Form.Text className="text-body-secondary">
            Default is Auto mode. Auto follows your operating system setting.
          </Form.Text>
        </Form.Group>
      </Card.Body>
    </Card>
    {/* Only allow local password-auth users to modify password/login email */}
    {isPassword && <div className="d-flex flex-wrap gap-2">
      <ChangeMyPassword />
      <ChangeMyLoginEmail />
    </div>}
    <Card>
      <Card.Body>
        <p className="mb-0">
          Read how your data is handled in the <NavLink to="/privacy">Privacy Notice</NavLink>.
        </p>
      </Card.Body>
    </Card>
    <DeleteMyAccount />
    {user?.uid && <TestEmailPanel uid={user.uid} />}
    {user?.uid && <EmailHistoryPanel key={user.uid} />}
    <PreferencesForm method="post" />
    <MyRoles />
  </div>
}

export default Preferences;



export async function action({ request }) {
  const authObj = store.getState()?.auth;
  if (!authObj || !authObj?.loggedIn) {
    console.error("Not logged in, can't update notification settings")
    return redirect("/");
  }

  if (request.method === "POST") {
    const formData = await request.formData();
    await savePreferences({
      uid: authObj.uid,
      formData,
      providerPhotoUrl: authObj.providerPhotoUrl || authObj.photoUrl,
      customPhotoUrl: authObj.customPhotoUrl,
    });
  }
  return redirect("/");
}
