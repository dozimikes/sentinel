const { contextBridge, ipcRenderer } = require('electron');

contextBridge.exposeInMainWorld('sentinelDesktop', {
  platform: process.platform,
  isStandalone: true,
  version: '1.0.0'
});
