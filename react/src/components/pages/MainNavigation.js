import { useEffect, useState } from "react";
import { NavLink } from "react-router-dom";
import { useSelector } from "react-redux";
import { Container, Nav, Navbar } from "react-bootstrap";
import styles from "./MainNavigation.module.css";
import { signOutCurrentUser } from "../../firebase";
import { preparePushSignOut, releasePushSignOut } from "../../push/webPush";
import useAdmin from "../../hooks/useAdmin";
import useRole from "../../hooks/useRole";
import { fetchPublicProfile } from "../../utils/publicProfiles";
import Button from "../UI/Button";
import Modal from "../UI/Modal";
import { applyThemeMode, getStoredThemeMode, subscribeToSystemThemeChanges } from "../../utils/themeMode";

const LoggedInElement = ({ name, email, onLogout, logoutBusy }) => {
  return (
    <div className={`${styles.logged_in} text-md-end`}>
      <div className="small text-uppercase text-body-secondary">Logged in as</div>
      <div className="fw-semibold">{name}</div>
      <div className="small text-break text-body-secondary">{email}</div>
      <Button type="button" variant="outline-secondary" className={styles.logged_in__btn} onClick={onLogout} disabled={logoutBusy}>
        {logoutBusy ? "Signing out..." : "Logout"}
      </Button>
    </div>
  );
};

function MainNavigation() {
  const [expanded, setExpanded] = useState(false);
  const authName = useSelector((state) => state.auth.name);
  const uid = useSelector((state) => state.auth.uid);
  const loggedIn = useSelector((state) => state.auth.loggedIn);
  const admin = useAdmin();
  const canChat = useRole("canChat");
  const email = useSelector((state) => state.auth.email);
  const [profileName, setProfileName] = useState("");
  const [logoutBusy, setLogoutBusy] = useState(false);
  const [logoutIssue, setLogoutIssue] = useState(null);
  useEffect(() => {
    setProfileName("");
    if (!uid) return undefined;
    let active = true;
    void fetchPublicProfile(uid)
      .then((profile) => {
        if (active && typeof profile?.name === "string") {
          setProfileName(profile.name);
        }
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [uid]);
  const name = profileName || authName;

  const signOut = async (skipPushCleanup = false) => {
    setLogoutBusy(true);
    if (!skipPushCleanup && uid) {
      try {
        await preparePushSignOut(uid);
      } catch (error) {
        setLogoutIssue({
          message: error?.message || "This browser's push subscription could not be cleaned up.",
          cleanupFailed: true,
        });
        setLogoutBusy(false);
        return;
      }
    }
    const result = await signOutCurrentUser();
    if (!result.ok) {
      if (uid) {
        releasePushSignOut(uid);
      }
      setLogoutIssue({ message: result.message || "Unable to clear this sign-in session.", cleanupFailed: false });
    } else {
      setLogoutIssue(null);
    }
    setLogoutBusy(false);
  };

  const staySignedIn = () => {
    if (uid) {
      releasePushSignOut(uid);
    }
    setLogoutIssue(null);
  };

  useEffect(() => {
    const mode = getStoredThemeMode();
    applyThemeMode(mode);

    if (mode !== "auto") {
      return undefined;
    }

    const handleChange = () => applyThemeMode("auto");
    return subscribeToSystemThemeChanges(handleChange);
  }, []);

  const navLinkClassName = ({ isActive }) =>
    `nav-link px-2 py-1 rounded ${styles.navLink} ${isActive ? `active ${styles.navLinkActive}` : ""}`;

  return (
    <header className="border-bottom">
      <Navbar expand="lg" bg="body-tertiary" className="py-2" expanded={expanded} onToggle={(exp) => setExpanded(exp)}>
        <Container fluid>
          <Navbar.Brand as={NavLink} to="/" className="fw-semibold">
            Pub Night Picker
          </Navbar.Brand>
          <Navbar.Toggle aria-controls="main-navbar" />
          <Navbar.Collapse id="main-navbar">
            <Nav className="me-auto mb-2 mb-lg-0 flex-wrap">
              <Nav.Link as={NavLink} to="/" end className={navLinkClassName} onClick={() => setExpanded(false)}>Home Page</Nav.Link>
              <Nav.Link as={NavLink} to="/help" end className={navLinkClassName} onClick={() => setExpanded(false)}>Help</Nav.Link>
              {canChat && <Nav.Link as={NavLink} to="/chat" end className={navLinkClassName} onClick={() => setExpanded(false)}>Chat Page</Nav.Link>}
              <Nav.Link as={NavLink} to="/venues" end className={navLinkClassName} onClick={() => setExpanded(false)}>
                {loggedIn ? "Manage Venues" : "View Venues"}
              </Nav.Link>
              {admin && <Nav.Link as={NavLink} to="/admin/users" className={navLinkClassName} onClick={() => setExpanded(false)}>Admin</Nav.Link>}
              {!loggedIn && <Nav.Link as={NavLink} to="/login" end className={navLinkClassName} onClick={() => setExpanded(false)}>Login</Nav.Link>}
              {loggedIn && <Nav.Link as={NavLink} to="/active_polls" end className={navLinkClassName} onClick={() => setExpanded(false)}>Active Polls</Nav.Link>}
              <Nav.Link as={NavLink} to="/current_meets" end className={navLinkClassName} onClick={() => setExpanded(false)}>Current Meets</Nav.Link>
              {loggedIn && <Nav.Link as={NavLink} to="/past_meets" end className={navLinkClassName} onClick={() => setExpanded(false)}>Past Meets</Nav.Link>}
              {loggedIn && <Nav.Link as={NavLink} to="/preferences" end className={navLinkClassName} onClick={() => setExpanded(false)}>My Preferences</Nav.Link>}
            </Nav>

            <div className={`${styles.controls} d-flex flex-column flex-lg-row align-items-start align-items-lg-center gap-2 gap-lg-3`}>
              {loggedIn && <LoggedInElement name={name || email} email={email} onLogout={() => { void signOut(); }} logoutBusy={logoutBusy} />}
            </div>
          </Navbar.Collapse>
        </Container>
      </Navbar>
      {logoutIssue && (
        <Modal onBackdropClick={logoutBusy ? undefined : staySignedIn}>
          <div className="d-flex flex-column gap-3" role="alertdialog" aria-labelledby="logout-cleanup-title" aria-describedby="logout-cleanup-message">
            <h2 className="h5 mb-0" id="logout-cleanup-title">
              {logoutIssue.cleanupFailed ? "Push cleanup failed" : "Sign-out failed"}
            </h2>
            <p className="mb-0" id="logout-cleanup-message">{logoutIssue.message}</p>
            {logoutIssue.cleanupFailed && (
              <p className="mb-0">Notifications may continue on this browser until its subscription is cleaned up.</p>
            )}
            <div className="d-flex flex-wrap justify-content-end gap-2">
              <Button type="button" variant="secondary" onClick={staySignedIn} disabled={logoutBusy}>
                Stay signed in
              </Button>
              {logoutIssue.cleanupFailed && (
                <Button type="button" variant="outline-secondary" onClick={() => { void signOut(true); }} disabled={logoutBusy}>
                  Sign out anyway
                </Button>
              )}
              <Button type="button" onClick={() => { void signOut(); }} disabled={logoutBusy}>
                Retry cleanup
              </Button>
            </div>
          </div>
        </Modal>
      )}
    </header>
  );
}

export default MainNavigation;
