import { useNavigate, useRouteLoaderData } from "react-router-dom";
import { useEffect, useState } from "react";
import { useSelector } from "react-redux";
import { requestLastOrders } from "../../utils/lastOrdersApi";
import { notifyError } from "../../utils/notify";

export async function loader({ params }) {
  const userId = params.userId;
  return {
    user_id: userId,
  };
}

function NotificationUnsub() {
  const uid = useSelector((state) => state.auth.uid);
  const loggedIn = useSelector((state) => state.auth.loggedIn);
  const { user_id } = useRouteLoaderData("user_id");
  const navigate = useNavigate();
  const [errorMessage, setErrorMessage] = useState("");

  useEffect(() => {
    if (!loggedIn || !uid || user_id !== uid) return;

    let active = true;
    const unsubscribe = async () => {
      try {
        await requestLastOrders(`/api/users/${encodeURIComponent(uid)}/private-profile`, {
          method: "PATCH",
          body: { notificationEmailEnabled: false },
        });
        if (active) navigate("/");
      } catch (err) {
        if (!active) return;
        console.error(err);
        notifyError(err?.message || "Unable to update your email preferences.");
        setErrorMessage("Unable to unsubscribe. Please try again.");
      }
    };

    void unsubscribe();
    return () => {
      active = false;
    };
  }, [user_id, uid, loggedIn, navigate]);

  const canUnsubscribe = loggedIn && uid && user_id === uid;
  return (
    <>
      <h1>Email Unsubscription</h1>
      {errorMessage ? (
        <p role="alert">{errorMessage}</p>
      ) : canUnsubscribe ? (
        <p role="status">Unsubscribing from notification emails...</p>
      ) : (
        <p>
          You attempted to unsubscribe a user that you are not logged in as.
          Please log in and retry
        </p>
      )}
    </>
  );
}
export default NotificationUnsub;
