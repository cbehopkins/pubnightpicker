import { Outlet } from 'react-router-dom';

import MainNavigation from './MainNavigation';
import ToastCenter from '../UI/ToastCenter';
import PwaInstallBanner from '../UI/PwaInstallBanner';
import PwaUpdateBanner from '../UI/PwaUpdateBanner';
import OfflineBanner from '../UI/OfflineBanner';

function RootLayout({ connectionStatus }) {
  return (
    <>
      <MainNavigation />
      <PwaUpdateBanner />
      <PwaInstallBanner />
      <OfflineBanner />
      {connectionStatus && (
        <div className="alert alert-secondary m-0 rounded-0 border-0 border-bottom py-2 px-3" role="status" aria-live="polite">
          <span className="small">{connectionStatus}</span>
        </div>
      )}
      <main>
        <Outlet />
      </main>
      <ToastCenter />
    </>
  );
}

export default RootLayout;
