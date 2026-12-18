import React from 'react';
import { renderToString } from 'react-dom/server';
import { AuthPortal } from './components/AuthPortal';

export function renderMarketingPage(): string {
  return renderToString(
    <AuthPortal
      config={{
        mode: 'central',
        rp_id: 'recall.grexie.com',
        public_url: 'https://recall.grexie.com',
        version: '1.0.0',
      }}
      theme="auto"
      onThemeChange={() => {}}
      onAuthenticated={() => {}}
    />,
  );
}
