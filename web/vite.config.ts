import { defineConfig } from 'vite';

// The frontend is its own service; all data comes from the Go admin API.
const adminApi = process.env.ADMIN_API_URL ?? 'http://127.0.0.1:8081';
const port = Number(process.env.WEB_PORT ?? 8082);
// Keep the browser's Host header (Vite's string shorthand would rewrite it) so
// the admin API's same-origin and DNS-rebinding checks see the real origin.
const target = { target: adminApi, changeOrigin: false };
const mcp = { target: process.env.MCP_PROXY_URL ?? 'http://127.0.0.1:8080', changeOrigin: false };
const proxy = {
  '/ds/mcp/admin': target,
  '/ds/mcp': mcp,
  '/.well-known/oauth-protected-resource/ds/mcp/admin': target,
  '/.well-known/oauth-protected-resource/': mcp,
  '/.well-known/oauth-authorization-server/': target,
  '/ds/.well-known/oauth-protected-resource/mcp/admin': target,
  '/ds/.well-known/oauth-protected-resource': mcp,
  '/ds/': target,
};

export default defineConfig({
  base: process.env.VITE_BASE_PATH ?? '/',
  esbuild: { jsx: 'automatic' },
  server: { host: '127.0.0.1', port, strictPort: true, proxy },
  preview: { host: '127.0.0.1', port, strictPort: true, proxy },
  build: {
    chunkSizeWarningLimit: 2000,
    rollupOptions: {
      // antd ships "use client" directives, which are meaningless in an SPA bundle.
      onwarn(warning, warn) {
        if (warning.code !== 'MODULE_LEVEL_DIRECTIVE') warn(warning);
      },
    },
  },
});
