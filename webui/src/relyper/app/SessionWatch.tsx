// relyper: Relyper-owned. Opens the sign-in dialog as soon as the sign-in has
// expired instead of leaving a page that silently fails (#129).
import React, { useEffect, useRef } from "react";
import { useShowModal } from "../../components/common/ModalManager";
import { LoginModal } from "../../features/auth/LoginModal";
import { useConfig } from "../../app/provider";
import { SESSION_EXPIRED_EVENT, storedTokenExpired } from "./session";

const CHECK_INTERVAL_MS = 60_000;

export const SessionWatch = () => {
  const showModal = useShowModal();
  const [config] = useConfig();
  const shown = useRef(false);
  // Until the first config has loaded, the startup check in
  // AuthenticationBoundary owns the sign-in dialog (and the hand-off after an
  // identity provider sign-in); a second dialog would race with it.
  const loaded = useRef(false);
  loaded.current = config !== null;

  useEffect(() => {
    const expire = () => {
      if (shown.current || !loaded.current) return;
      shown.current = true;
      showModal(<LoginModal />);
    };
    const check = () => {
      if (document.visibilityState === "visible" && storedTokenExpired()) {
        expire();
      }
    };
    window.addEventListener(SESSION_EXPIRED_EVENT, expire);
    document.addEventListener("visibilitychange", check);
    window.addEventListener("focus", check);
    const timer = setInterval(check, CHECK_INTERVAL_MS);
    check();
    return () => {
      window.removeEventListener(SESSION_EXPIRED_EVENT, expire);
      document.removeEventListener("visibilitychange", check);
      window.removeEventListener("focus", check);
      clearInterval(timer);
    };
  }, [showModal]);

  return null;
};
