import React, { useState } from 'react';
import { Check, Copy, Moon, Sun, Trash2 } from 'lucide-react';
import { AppSettings } from '../types';
import { pruneHistory } from '../api/client';
import { AccessPanel } from './AccessPanel';

interface SettingsViewProps {
  settings: AppSettings;
  onUpdateSettings: (patch: Partial<AppSettings>) => void;
  authEnabled: boolean;
  onAuthChanged: (enabled: boolean) => void;
  onSignedOut: () => void;
}

export const SettingsView: React.FC<SettingsViewProps> = ({
  settings,
  onUpdateSettings,
  authEnabled,
  onAuthChanged,
  onSignedOut,
}) => {
  const [pruneResult, setPruneResult] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  const handlePrune = async () => {
    try {
      const deleted = await pruneHistory(settings.retention_days, settings.max_snapshots);
      setPruneResult(`Removed ${deleted} old ${deleted === 1 ? 'snapshot' : 'snapshots'}`);
    } catch (err: unknown) {
      setPruneResult(err instanceof Error ? err.message : 'Prune failed');
    }
  };

  const handleCopyRepo = () => {
    navigator.clipboard?.writeText('https://cpan.zip').then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    });
  };

  return (
    <div className="settings-container">
      <div className="settings-stack">
        <div className="settings-grid">
          <div className="panel-box">
            <h3>Visualization</h3>

            <div className="setting-row">
              <div>
                <div className="setting-title">Treemap shading</div>
                <div className="setting-desc">Parabolic 3D cushion ridges or flat tiles</div>
              </div>
              <select
                className="dsm-select"
                aria-label="Treemap shading"
                value={settings.treemap_shading}
                onChange={(e) => onUpdateSettings({ treemap_shading: e.target.value as 'cushion' | 'flat' })}
              >
                <option value="cushion">Cushion 3D</option>
                <option value="flat">Flat</option>
              </select>
            </div>

            <div className="setting-row">
              <div>
                <div className="setting-title">Color scheme</div>
                <div className="setting-desc">Group hues by extension, branch, or depth</div>
              </div>
              <select
                className="dsm-select"
                aria-label="Color scheme"
                value={settings.treemap_color_by}
                onChange={(e) =>
                  onUpdateSettings({ treemap_color_by: e.target.value as 'extension' | 'folder' | 'depth' })
                }
              >
                <option value="extension">File extension</option>
                <option value="folder">Folder branch</option>
                <option value="depth">Tree depth</option>
              </select>
            </div>

            <div className="setting-row">
              <div>
                <div className="setting-title">Minimum tile area</div>
                <div className="setting-desc">Skip tiny tiles under this pixel threshold</div>
              </div>
              <select
                className="dsm-select"
                aria-label="Minimum tile area"
                value={settings.min_rect_size}
                onChange={(e) => onUpdateSettings({ min_rect_size: Number(e.target.value) })}
              >
                <option value={1}>1 px² (dense)</option>
                <option value={4}>4 px² (balanced)</option>
                <option value={16}>16 px² (coarse)</option>
              </select>
            </div>

            <div className="setting-row">
              <div>
                <div className="setting-title">Theme</div>
                <div className="setting-desc">Dark or light workspace appearance</div>
              </div>
              <button
                type="button"
                className="dsm-btn"
                onClick={() => onUpdateSettings({ theme: settings.theme === 'dark' ? 'light' : 'dark' })}
              >
                {settings.theme === 'dark' ? <Sun size={16} strokeWidth={1.5} /> : <Moon size={16} strokeWidth={1.5} />}
                <span>{settings.theme === 'dark' ? 'Switch to light' : 'Switch to dark'}</span>
              </button>
            </div>
          </div>

          <div className="panel-box">
            <h3>Scanner accuracy & retention</h3>

            <div className="setting-row">
              <div>
                <div className="setting-title">Skip Synology snapshots</div>
                <div className="setting-desc">Exclude #snapshot and @sharesnap trees</div>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={settings.skip_snapshots}
                aria-label="Skip Synology snapshots"
                className="toggle-switch"
                onClick={() => onUpdateSettings({ skip_snapshots: !settings.skip_snapshots })}
              >
                <span className="toggle-thumb" />
              </button>
            </div>

            <div className="setting-row">
              <div>
                <div className="setting-title">Stay on single filesystem</div>
                <div className="setting-desc">Do not cross mount boundaries</div>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={settings.one_filesystem}
                aria-label="Stay on single filesystem"
                className="toggle-switch"
                onClick={() => onUpdateSettings({ one_filesystem: !settings.one_filesystem })}
              >
                <span className="toggle-thumb" />
              </button>
            </div>

            <div className="setting-row">
              <div>
                <div className="setting-title">Maximum snapshots kept</div>
                <div className="setting-desc">Auto-prune oldest SQLite snapshots</div>
              </div>
              <select
                className="dsm-select"
                aria-label="Maximum snapshots kept"
                value={settings.max_snapshots}
                onChange={(e) => onUpdateSettings({ max_snapshots: Number(e.target.value) })}
              >
                <option value={10}>10 snapshots</option>
                <option value={25}>25 snapshots</option>
                <option value={50}>50 snapshots</option>
                <option value={100}>100 snapshots</option>
              </select>
            </div>

            <div className="setting-row">
              <div>
                <div className="setting-title">Retention window</div>
                <div className="setting-desc">Expire snapshots older than this</div>
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                <select
                  className="dsm-select"
                  aria-label="Retention window"
                  value={settings.retention_days}
                  onChange={(e) => onUpdateSettings({ retention_days: Number(e.target.value) })}
                >
                  <option value={7}>7 days</option>
                  <option value={30}>30 days</option>
                  <option value={90}>90 days</option>
                  <option value={365}>365 days</option>
                </select>
                <button type="button" className="dsm-btn" onClick={handlePrune}>
                  <Trash2 size={14} strokeWidth={1.5} />
                  <span>Prune</span>
                </button>
              </div>
            </div>

            {pruneResult && (
              <div className="text-secondary" style={{ fontSize: '12px', marginTop: '8px' }}>
                {pruneResult}
              </div>
            )}
          </div>
        </div>

        <AccessPanel enabled={authEnabled} onChanged={onAuthChanged} onSignedOut={onSignedOut} />

        <div className="panel-box">
          <h3>Package Center source</h3>
          <p className="text-secondary" style={{ fontSize: '13px' }}>
            Add the community source in DSM Package Center under Settings ➔ Package Sources:
          </p>

          <div className="repo-url-display">
            <code>https://cpan.zip</code>
            <button type="button" className="dsm-btn dsm-btn-sm" onClick={handleCopyRepo}>
              {copied ? <Check size={14} strokeWidth={1.5} /> : <Copy size={14} strokeWidth={1.5} />}
              <span>{copied ? 'Copied' : 'Copy'}</span>
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
