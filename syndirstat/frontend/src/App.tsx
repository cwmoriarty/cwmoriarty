import React, { useState, useEffect, useCallback, useRef } from 'react';
import { X } from 'lucide-react';
import { AppSettings, ViewTab, VolumeInfo, ScanSnapshot, ScanProgress } from './types';
import {
  fetchVolumes,
  fetchSettings,
  saveSettings,
  startScan,
  cancelScan,
  fetchLatestSnapshot,
  fetchSnapshotById,
  subscribeScanEvents,
} from './api/client';
import { Navigation } from './components/Navigation';
import { Overview } from './components/Overview';
import { TreemapView } from './components/TreemapView';
import { DirectoryTree } from './components/DirectoryTree';
import { FileList } from './components/FileList';
import { FileTypes } from './components/FileTypes';
import { HistoryView } from './components/HistoryView';
import { SettingsView } from './components/SettingsView';

const DEFAULT_SETTINGS: AppSettings = {
  retention_days: 30,
  max_snapshots: 25,
  theme: 'dark',
  treemap_shading: 'cushion',
  treemap_color_by: 'extension',
  min_rect_size: 4,
  skip_snapshots: true,
  one_filesystem: true,
};

const TAB_ORDER: ViewTab[] = [
  'overview',
  'treemap',
  'directories',
  'files',
  'filetypes',
  'history',
  'settings',
];

export const App: React.FC = () => {
  const [currentTab, setCurrentTab] = useState<ViewTab>('overview');
  const [volumes, setVolumes] = useState<VolumeInfo[]>([]);
  const [selectedPath, setSelectedPath] = useState<string>('');
  const [snapshot, setSnapshot] = useState<ScanSnapshot | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  // Cross-tab navigation handoffs
  const [treemapFocusPath, setTreemapFocusPath] = useState<string | null>(null);
  const [dirFilter, setDirFilter] = useState<string | undefined>(undefined);
  const [fileExtFilter, setFileExtFilter] = useState<string | undefined>(undefined);

  const [settings, setSettings] = useState<AppSettings>(() => {
    const cachedTheme = localStorage.getItem('syndirstat_theme');
    return {
      ...DEFAULT_SETTINGS,
      theme: cachedTheme === 'light' ? 'light' : 'dark',
    };
  });

  const [progress, setProgress] = useState<ScanProgress>({
    active: false,
    current_path: '',
    scanned_files: 0,
    scanned_dirs: 0,
    scanned_bytes: 0,
    elapsed_seconds: 0,
    scan_rate: 0,
    has_result: false,
  });

  const wasActiveRef = useRef(false);
  const loadedSnapshotIdRef = useRef<string | undefined>(undefined);

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', settings.theme);
    localStorage.setItem('syndirstat_theme', settings.theme);
  }, [settings.theme]);

  // Global keyboard shortcuts (1-7 switch tabs when not typing in a field)
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const tag = document.activeElement?.tagName;
      if (tag === 'INPUT' || tag === 'SELECT' || tag === 'TEXTAREA') return;
      const num = parseInt(e.key, 10);
      if (num >= 1 && num <= TAB_ORDER.length) {
        setCurrentTab(TAB_ORDER[num - 1]);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  useEffect(() => {
    let mounted = true;

    const init = async () => {
      try {
        const [vols, serverSettings] = await Promise.all([
          fetchVolumes(),
          fetchSettings().catch(() => DEFAULT_SETTINGS),
        ]);
        if (!mounted) return;
        setVolumes(vols);
        setSettings(serverSettings);
        if (vols.length > 0) {
          setSelectedPath(vols[0].mount_path);
        }

        try {
          const latest = await fetchLatestSnapshot();
          if (mounted) {
            setSnapshot(latest);
            loadedSnapshotIdRef.current = latest.id;
          }
        } catch {
          // No previous snapshot yet
        }
      } catch (err: unknown) {
        if (mounted) {
          setErrorMsg(err instanceof Error ? err.message : 'Initialization failed');
        }
      }
    };
    init();

    const unsub = subscribeScanEvents((p) => {
      setProgress(p);
      if (p.active) {
        wasActiveRef.current = true;
      } else {
        if (p.error) {
          setErrorMsg(p.error);
        }
        const isNewCompletion =
          p.has_result &&
          (wasActiveRef.current || (p.snapshot_id && p.snapshot_id !== loadedSnapshotIdRef.current));

        wasActiveRef.current = false;
        if (isNewCompletion) {
          fetchLatestSnapshot()
            .then((snap) => {
              loadedSnapshotIdRef.current = snap.id;
              setTreemapFocusPath(null);
              setSnapshot(snap);
            })
            .catch((err: unknown) => {
              setErrorMsg(err instanceof Error ? err.message : 'Failed loading scan result');
            });
        }
      }
    });

    return () => {
      mounted = false;
      unsub();
    };
  }, []);

  const handleStartScan = async () => {
    if (!selectedPath.trim()) return;
    setErrorMsg(null);
    try {
      await startScan(selectedPath, {
        skip_snapshots: settings.skip_snapshots,
        one_filesystem: settings.one_filesystem,
      });
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to start scan');
    }
  };

  const handleCancelScan = async () => {
    try {
      await cancelScan();
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to stop scan');
    }
  };

  const handleLoadSnapshot = useCallback(async (id: string) => {
    setErrorMsg(null);
    try {
      const snap = await fetchSnapshotById(id);
      loadedSnapshotIdRef.current = snap.id;
      setTreemapFocusPath(null);
      setSnapshot(snap);
      setCurrentTab('treemap');
    } catch (err: unknown) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to load snapshot');
    }
  }, []);

  const handleUpdateSettings = useCallback((patch: Partial<AppSettings>) => {
    setSettings((prev) => {
      const next = { ...prev, ...patch };
      saveSettings(next).catch((err) => console.error('Failed persisting settings:', err));
      return next;
    });
  }, []);

  const handleInspectExtension = useCallback((ext: string) => {
    setFileExtFilter(ext);
    setCurrentTab('files');
  }, []);

  const handleInspectDirectoriesFilter = useCallback((filter: string) => {
    setDirFilter(filter);
    setCurrentTab('directories');
  }, []);

  const handleOpenInTreemap = useCallback((path: string) => {
    setTreemapFocusPath(path);
    setCurrentTab('treemap');
  }, []);

  return (
    <div className="dsm-app">
      <Navigation
        currentTab={currentTab}
        onTabChange={setCurrentTab}
        volumes={volumes}
        selectedPath={selectedPath}
        onPathChange={setSelectedPath}
        onStartScan={handleStartScan}
        onCancelScan={handleCancelScan}
        progress={progress}
        theme={settings.theme}
        onToggleTheme={() =>
          handleUpdateSettings({ theme: settings.theme === 'dark' ? 'light' : 'dark' })
        }
      />

      {errorMsg && (
        <div className="app-banner app-banner-error" role="alert">
          <span>{errorMsg}</span>
          <button
            type="button"
            className="dsm-btn dsm-btn-sm"
            onClick={() => setErrorMsg(null)}
            aria-label="Dismiss error"
          >
            <X size={14} strokeWidth={1.5} />
          </button>
        </div>
      )}

      <main className="app-main-content">
        {currentTab === 'overview' && (
          <Overview
            snapshot={snapshot}
            volumes={volumes}
            selectedPath={selectedPath}
            onNavigateTab={setCurrentTab}
            onInspectExtension={handleInspectExtension}
            onInspectDirectoriesFilter={handleInspectDirectoriesFilter}
          />
        )}

        {currentTab === 'treemap' && (
          <TreemapView
            rootNode={snapshot?.root || null}
            focusPath={treemapFocusPath}
            shadingMode={settings.treemap_shading}
            colorBy={settings.treemap_color_by}
            minRectSize={settings.min_rect_size}
            onShadingChange={(mode) => handleUpdateSettings({ treemap_shading: mode })}
            onColorByChange={(mode) => handleUpdateSettings({ treemap_color_by: mode })}
          />
        )}

        {currentTab === 'directories' && (
          <DirectoryTree
            rootNode={snapshot?.root || null}
            initialFilter={dirFilter}
            onOpenInTreemap={handleOpenInTreemap}
          />
        )}

        {currentTab === 'files' && (
          <FileList
            rootNode={snapshot?.root || null}
            initialExt={fileExtFilter}
          />
        )}

        {currentTab === 'filetypes' && (
          <FileTypes
            extensions={snapshot?.extensions || []}
            onSelectExtension={handleInspectExtension}
          />
        )}

        {currentTab === 'history' && (
          <HistoryView
            onLoadSnapshot={handleLoadSnapshot}
            latestSnapshotId={snapshot?.id}
            defaultPath={selectedPath}
          />
        )}

        {currentTab === 'settings' && (
          <SettingsView
            settings={settings}
            onUpdateSettings={handleUpdateSettings}
          />
        )}
      </main>
    </div>
  );
};
