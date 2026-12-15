import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { TrimApp } from '@trimjs/web-app';

const API_BASE = '/app/trackout/api';
const VIDEO_EXTENSIONS = [
  '.mp4', '.m4v', '.mkv', '.mov', '.avi', '.ts', '.m2ts',
  '.webm', '.flv', '.wmv', '.mpg', '.mpeg', '.3gp',
];
const PICKER_SIDEBAR = ['myFiles', 'otherShare', 'favorites', 'external'];
const SAMPLE_RATE_OPTIONS = [0, 16000, 22050, 32000, 44100, 48000, 96000];
const CHANNEL_OPTIONS = [
  { value: 0, label: '保持源' },
  { value: 1, label: '单声道' },
  { value: 2, label: '立体声' },
];

let trimSdk = null;

function getTrimSdk() {
  if (!trimSdk) trimSdk = new TrimApp();
  return trimSdk;
}

function pathsFromPicker(result) {
  if (!result) return [];
  if (Array.isArray(result.data)) return result.data;
  if (Array.isArray(result.path)) return result.path;
  return [];
}

async function pickUserPaths(params) {
  const sdk = getTrimSdk();
  if (sdk.isStandaloneWeb) {
    throw new Error('请在 fnOS 应用内打开后使用原生文件选择器');
  }
  const result = await sdk.pickUserFile(params);
  if (result && typeof result.code === 'number' && result.code !== 0) {
    throw new Error(result.msg || '文件选择或授权失败');
  }
  return pathsFromPicker(result)
    .map((path) => String(path || '').trim())
    .filter(Boolean);
}

function videoEntryFromPath(path) {
  const name = basename(path);
  if (!name) return null;
  return {
    name,
    path,
    isDir: false,
    title: name.replace(/\.[^.\\/]+$/, ''),
  };
}

const FORMAT_LABELS = {
  mp3: 'MP3（192 kbps 默认）',
  m4a: 'M4A / AAC（AAC 源流拷贝）',
  flac: 'FLAC（无损）',
  wav: 'WAV（无损 PCM）',
};

const PRESET_GROUPS = [
  { key: 'flac', label: '无损 · FLAC' },
  { key: 'wav', label: '无损 · WAV' },
  { key: 'm4a', label: 'M4A / AAC' },
  { key: 'mp3', label: 'MP3 · 音质从高到低' },
];

const PRESET_FORMAT_RANK = { flac: 4, wav: 4, m4a: 3, mp3: 2 };

function presetQualityScore(preset) {
  const rank = PRESET_FORMAT_RANK[preset.format] || 1;
  const bitrate = Number(preset.bitrateKbps) || 0;
  const sampleRate = Number(preset.sampleRate) || 0;
  const channels = Number(preset.channels) || 0;
  return rank * 1_000_000_000 + bitrate * 1_000_000 + sampleRate * 10 + channels;
}

const STATUS_LABELS = {
  queued: '排队中',
  running: '转换中',
  done: '已完成',
  canceled: '已取消',
  failed: '失败',
};

const DEFAULT_NAME_FILTER = '西瓜视频;bilibili;抖音;DVDx;1920x1080;1080p;720p;mp5hd3;第*集;第*话;第*期;00*;01;02;0*';
const DEFAULT_FILTER_TERMS = new Set(DEFAULT_NAME_FILTER.split(';').map((term) => term.trim()).filter(Boolean));
// Mirrors backend DefaultBuiltInCleanup; kept here for the pre-config preview.
const DEFAULT_BUILTIN_CLEANUP = [
  String.raw`[\[\]【】［］「」『』()（）{}｛｝]`,
  String.raw`(?:bilibili|bili|抖音|西瓜视频|快手|youtube|腾讯视频|爱奇艺|优酷|芒果tv|acfun|niconico|tiktok|twitter|instagram|facebook|直播回放)`,
  String.raw`(?:19|20)\d{2}[-._年/]?\d{1,2}[-._月/]?\d{1,2}日?|\d{8}|(?:19|20)\d{2}年?\d{1,2}月?`,
  String.raw`\b\d{3,4}\s?[x×]\s?\d{3,4}(?:i|p)?\b`,
  String.raw`(?:4k|8k|2k|1080p|720p|480p|360p|2160p|60fps|30fps|hdr|蓝光|高清|超清|原画|fullhd)`,
  String.raw`(?:s\d{1,2}e\d{1,3}|ep\s?\d{1,3}|第\s?\d{1,3}\s?[集话期]|vol\.?\s?\d{1,3})`,
  String.raw`[_．\.＋+|｜～~]+`,
].join(';');
const JUNK_WORD_RE = /^(?:完整版|官方|official|mv|pv|竖屏|字幕版|中字|无字幕|纯音频|audio|aac|mp3|flac|wav|h264|h265|x264|x265|10bit|hd|sd|web|webm|mp4|mkv|mov|avi|ts|flv|dvd|dvdrip|rip|dhx|hdtv|bluray|bdrip)$/i;
const WORD_TRIM_RE = /^[-—–·:：|｜,，]+|[-—–·:：|｜,，]+$/g;
const EDGE_TRIM_RE = /^[\s.\-—–·:：|｜,，]+|[\s.\-—–·:：|｜,，]+$/g;

function defaultSubtitleChoice(info) {
  if (info.hasSidecar) return '0';
  const firstText = (info.subtitleTracks || []).findIndex((track) => !track.isBitmap);
  return firstText >= 0 ? String(firstText + 1) : '-1';
}

function trackOptionLabel(track, tracks, prefix, index) {
  if (!track.label) return `${prefix}${index + 1}`;
  const same = tracks.filter((item) => item.label === track.label);
  return same.length > 1 ? `${track.label} ${same.indexOf(track) + 1}` : track.label;
}

function splitFilterTerms(value) {
  return (value || '').split(';').map((term) => term.trim()).filter(Boolean);
}

function splitFilterTermsByPriority(value) {
  const userTerms = [];
  const defaultTerms = [];
  for (const term of splitFilterTerms(value)) {
    if (DEFAULT_FILTER_TERMS.has(term)) defaultTerms.push(term);
    else userTerms.push(term);
  }
  return { userTerms, defaultTerms };
}

function escapeRegExpChar(ch) {
  return ch.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function compileSimplePatterns(terms) {
  const patterns = [];
  for (const term of terms) {
    let source = '';
    for (const ch of term) source += ch === '*' ? '.' : escapeRegExpChar(ch);
    try {
      patterns.push(new RegExp(source, 'i'));
    } catch {
      // Invalid simple terms should be impossible, but never break the preview.
    }
  }
  return patterns;
}

function builtInRegexSource(raw) {
  // Go rule strings may start with (?i); the 'i' flag is applied globally in JS.
  return raw.startsWith('(?i)') ? raw.slice(4) : raw;
}

function compileBuiltInPatterns(value) {
  const patterns = [];
  for (const raw of (value || '').split(';')) {
    const pattern = builtInRegexSource(raw.trim());
    if (!pattern) continue;
    try {
      patterns.push(new RegExp(pattern, 'gi'));
    } catch {
      // Ignore invalid rules during preview; submission validates them.
    }
  }
  return patterns;
}

function validateBuiltInCleanup(value) {
  for (const part of (value || '').split(';')) {
    const pattern = builtInRegexSource(part.trim());
    if (!pattern) continue;
    try {
      new RegExp(pattern, 'gi');
    } catch (err) {
      return `高级正则规则“${part.trim()}”无效：${err.message}`;
    }
  }
  return '';
}

function compileFilterPatternParts(simpleValue) {
  const { userTerms, defaultTerms } = splitFilterTermsByPriority(simpleValue);
  return {
    userPatterns: compileSimplePatterns(userTerms),
    defaultPatterns: compileSimplePatterns(defaultTerms),
  };
}

function applyFilterPatterns(value, patterns) {
  let result = value || '';
  for (const pattern of patterns) result = result.replace(pattern, ' ');
  return result;
}

function cleanTitleBase(base, builtInPatterns) {
  let text = base || '';
  for (const pattern of builtInPatterns) text = text.replace(pattern, ' ');
  const words = [];
  for (const word of text.split(/\s+/)) {
    const trimmed = word.replace(WORD_TRIM_RE, '');
    if (!trimmed || JUNK_WORD_RE.test(trimmed)) continue;
    words.push(trimmed);
  }
  return words.join(' ').replace(EDGE_TRIM_RE, '').replace(/\s+/g, ' ') || base;
}

function previewOutputName(path, simpleValue, builtInPatterns) {
  const raw = basename(path || '').replace(/\.[^.\\/]+$/, '');
  const { userPatterns, defaultPatterns } = compileFilterPatternParts(simpleValue);
  let result = applyFilterPatterns(raw, userPatterns);
  if (!result.trim()) return 'audio';
  result = cleanTitleBase(result, builtInPatterns);
  result = applyFilterPatterns(result, defaultPatterns);
  result = result.replace(/\s+/g, ' ').trim().replace(EDGE_TRIM_RE, '');
  result = result.replace(/[\\/:*?"<>|｜]+/g, '_').replace(/_+/g, '_');
  return result || 'audio';
}

async function api(path, options = {}) {
  const response = await fetch(`${API_BASE}${path}`, {
    ...options,
    headers: {
      'Content-Type': 'application/json',
      ...(options.headers || {}),
    },
  });
  const text = await response.text();
  let data = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }
  if (!response.ok) {
    throw new Error(data && data.error ? data.error : `请求失败（${response.status}）`);
  }
  return data;
}

function formatBytes(bytes) {
  if (!bytes || bytes < 0) return '—';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

function basename(path) {
  if (!path) return '';
  const parts = path.split('/').filter(Boolean);
  return parts[parts.length - 1] || path;
}

function parentOf(path) {
  const parts = path.split('/').filter(Boolean);
  if (parts.length <= 1) return '';
  return '/' + parts.slice(0, -1).join('/');
}

function withinAny(path, roots) {
  if (!path) return false;
  return roots.some((root) => path === root || path.startsWith(root.replace(/\/$/, '') + '/'));
}

function parseList(value) {
  return value
    .split(/[,，\s]+/)
    .map((item) => item.trim().toLowerCase())
    .filter(Boolean);
}

export default function App() {
  const [config, setConfig] = useState(null);
  const [concurrency, setConcurrency] = useState(0);
  const [currentDir, setCurrentDir] = useState('');
  const [entries, setEntries] = useState([]);
  const [selected, setSelected] = useState([]);
  const [scanRoots, setScanRoots] = useState([]);
  const [recursive, setRecursive] = useState(true);
  const [extensions, setExtensions] = useState('');
  const [minMB, setMinMB] = useState('');
  const [maxMB, setMaxMB] = useState('');
  const [excludeKeywords, setExcludeKeywords] = useState('');
  const [format, setFormat] = useState('mp3');
  const [bitrate, setBitrate] = useState(192);
  const [sampleRate, setSampleRate] = useState(0);
  const [channels, setChannels] = useState(0);
  const [presetName, setPresetName] = useState('');
  const [nameFilter, setNameFilter] = useState(DEFAULT_NAME_FILTER);
  const [builtInCleanup, setBuiltInCleanup] = useState(DEFAULT_BUILTIN_CLEANUP);
  const [artist, setArtist] = useState('');
  const [generateLyrics, setGenerateLyrics] = useState(true);
  const [outputDir, setOutputDir] = useState('');
  const [probeInfo, setProbeInfo] = useState({});
  const [trackChoice, setTrackChoice] = useState({});
  const [subtitleChoice, setSubtitleChoice] = useState({});
  const [tasks, setTasks] = useState([]);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);
  const [probing, setProbing] = useState(false);

  const roots = useMemo(() => config?.roots || [], [config]);
  const presets = useMemo(() => config?.presets || [], [config]);
  const groupedPresets = useMemo(() => {
    const groups = PRESET_GROUPS.map(({ key, label }) => ({
      label,
      items: presets
        .filter((preset) => preset.format === key)
        .sort((a, b) => presetQualityScore(b) - presetQualityScore(a)),
    })).filter((group) => group.items.length > 0);
    const knownFormats = new Set(PRESET_GROUPS.map((group) => group.key));
    const others = presets
      .filter((preset) => !knownFormats.has(preset.format))
      .sort((a, b) => presetQualityScore(b) - presetQualityScore(a));
    if (others.length > 0) groups.push({ label: '其他', items: others });
    return groups;
  }, [presets]);
  const canDeletePreset = presets.some(
    (item) => item.name === presetName && item.description === '自定义预设',
  );
  const usesBitrate = format === 'mp3' || format === 'm4a';
  const minConcurrency = config?.minConcurrency || 1;
  const maxConcurrency = config?.maxConcurrency || 8;
  const historyLimit = config?.historyLimit || 200;
  const builtInPatterns = useMemo(() => compileBuiltInPatterns(builtInCleanup), [builtInCleanup]);
  const previewNames = useMemo(() => {
    const names = {};
    for (const item of selected) {
      names[item.path] = previewOutputName(item.path, nameFilter, builtInPatterns);
    }
    return names;
  }, [selected, nameFilter, builtInPatterns]);
  const hasBitmapSubtitle = useMemo(
    () =>
      selected.some((item) =>
        (probeInfo[item.path]?.subtitleTracks || []).some((track) => track.isBitmap),
      ),
    [selected, probeInfo],
  );

  const loadDir = useCallback(async (path) => {
    if (!path) return;
    try {
      const data = await api(`/paths?path=${encodeURIComponent(path)}`);
      setCurrentDir(path);
      setEntries(data.entries || []);
      setError('');
    } catch (err) {
      setError(err.message);
    }
  }, []);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        await api('/user-files/refresh', { method: 'POST', body: '{}' });
      } catch {
        // Local development has no fnOS user context; configured roots still work.
      }
      try {
        const data = await api('/config');
        if (cancelled) return;
        setConfig(data);
        setConcurrency(data.concurrency || 0);
        setOutputDir(data.defaultOutput || '');
        if (data.defaultFormat) setFormat(data.defaultFormat);
        setBitrate(data.defaultBitrateKbps || 192);
        if (data.defaultSampleRate !== undefined) setSampleRate(data.defaultSampleRate);
        if (data.defaultChannels !== undefined) setChannels(data.defaultChannels);
        if (data.defaultNameFilter !== undefined) setNameFilter(data.defaultNameFilter);
        if (data.defaultBuiltInCleanup !== undefined) setBuiltInCleanup(data.defaultBuiltInCleanup);
        if (data.roots && data.roots.length > 0) loadDir(data.roots[0]);
      } catch (err) {
        if (!cancelled) setError(err.message);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [loadDir]);

  useEffect(() => {
    api('/tasks')
      .then((data) => setTasks(data.tasks || []))
      .catch(() => {});

    const stream = new EventSource(`${API_BASE}/tasks/events`);
    stream.addEventListener('snapshot', (event) => {
      try {
        setTasks(JSON.parse(event.data).tasks || []);
      } catch {
        // ignore malformed event
      }
    });
    stream.addEventListener('task', (event) => {
      try {
        const task = JSON.parse(event.data);
        setTasks((previous) => {
          const index = previous.findIndex((item) => item.id === task.id);
          if (index === -1) return [task, ...previous];
          const next = [...previous];
          next[index] = task;
          return next;
        });
      } catch {
        // ignore malformed event
      }
    });
    return () => stream.close();
  }, []);

  useEffect(() => {
    let cancelled = false;
    if (selected.length === 0) {
      setProbeInfo({});
      setTrackChoice({});
      setSubtitleChoice({});
      return undefined;
    }
    const paths = selected.map((item) => item.path);
    setProbing(true);
    Promise.all(
      paths.map(async (path) => {
        try {
          const data = await api('/probe', {
            method: 'POST',
            body: JSON.stringify({ path }),
          });
          return [path, {
            audioTracks: data.audioTracks || [],
            subtitleTracks: data.subtitleTracks || [],
            hasSidecar: Boolean(data.hasSidecarSubtitle),
          }];
        } catch {
          return [path, { audioTracks: [], subtitleTracks: [], hasSidecar: false }];
        }
      }),
    )
      .then((pairs) => {
        if (cancelled) return;
        setProbeInfo(Object.fromEntries(pairs));
        setSubtitleChoice((previous) => {
          const next = { ...previous };
          for (const [path, info] of pairs) {
            const current = next[path];
            if (current !== undefined) {
              const selected = Number(current);
              const track = selected > 0 ? info.subtitleTracks[selected - 1] : null;
              if (current === '-1' || (current === '0' && info.hasSidecar) || (track && !track.isBitmap)) {
                continue;
              }
            }
            next[path] = defaultSubtitleChoice(info);
          }
          return next;
        });
      })
      .finally(() => {
        if (!cancelled) setProbing(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selected]);

  const toggleFile = (entry) => {
    setError('');
    setNotice('');
    setSelected((previous) => {
      const exists = previous.some((item) => item.path === entry.path);
      return exists ? previous.filter((item) => item.path !== entry.path) : [...previous, entry];
    });
  };

  const selectVisibleFiles = () => {
    const visible = entries.filter((entry) => !entry.isDir);
    setSelected((previous) => {
      const map = new Map(previous.map((item) => [item.path, item]));
      visible.forEach((item) => map.set(item.path, item));
      return [...map.values()];
    });
  };

  const clearSelection = () => {
    setSelected([]);
    setNotice('');
  };

  const applyPreset = (name) => {
    const preset = presets.find((item) => item.name === name);
    if (!preset) return;
    setFormat(preset.format);
    setBitrate(preset.bitrateKbps || 192);
    setSampleRate(preset.sampleRate || 0);
    setChannels(preset.channels || 0);
    setGenerateLyrics(Boolean(preset.generateLyrics));
    setPresetName(preset.name);
    setNotice(`已应用预设：${preset.name}`);
    setError('');
  };

  const savePreset = async () => {
    const selectedPreset = presets.find((item) => item.name === presetName);
    const defaultName = selectedPreset?.description === '自定义预设' ? selectedPreset.name : '';
    const answer = window.prompt('输入预设名称（最多 40 字，不能与内置预设同名）', defaultName);
    if (answer === null) return;
    const name = answer.trim();
    if (!name) {
      setError('预设名称不能为空');
      return;
    }
    setBusy(true);
    setError('');
    setNotice('');
    try {
      const data = await api('/presets', {
        method: 'POST',
        body: JSON.stringify({
          name,
          format,
          bitrateKbps: usesBitrate ? Number(bitrate) || 192 : 0,
          sampleRate: Number(sampleRate) || 0,
          channels: Number(channels) || 0,
          generateLyrics,
        }),
      });
      setConfig((previous) => ({ ...(previous || {}), presets: data.presets || [] }));
      setPresetName(name);
      setNotice(`已保存预设：${name}`);
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const deletePreset = async () => {
    const preset = presets.find((item) => item.name === presetName);
    if (!preset || preset.description !== '自定义预设') {
      setError('请先选择一个自定义预设');
      return;
    }
    if (!window.confirm(`删除预设“${preset.name}”？`)) return;
    setBusy(true);
    setError('');
    setNotice('');
    try {
      const data = await api(`/presets/${encodeURIComponent(preset.name)}`, { method: 'DELETE' });
      setConfig((previous) => ({ ...(previous || {}), presets: data.presets || [] }));
      setPresetName('');
      setNotice(`已删除预设：${preset.name}`);
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const toggleScanRoot = (root) => {
    setScanRoots((previous) =>
      previous.includes(root) ? previous.filter((item) => item !== root) : [...previous, root],
    );
  };

  const authorizePickerPaths = async (paths) => {
    const data = await api('/user-files/grant', {
      method: 'POST',
      body: JSON.stringify({ paths }),
    });
    return data.paths || [];
  };

  const pickVideoFiles = async () => {
    setBusy(true);
    setError('');
    setNotice('');
    try {
      const chosen = await pickUserPaths({
        directory: false,
        multiple: true,
        accept: VIDEO_EXTENSIONS,
        sidebarGroup: PICKER_SIDEBAR,
        title: '选择并授权视频文件',
        okText: '确认授权',
      });
      if (chosen.length === 0) {
        setNotice('未选择视频文件');
        return;
      }
      const granted = await authorizePickerPaths(chosen);
      const entries = (granted.length > 0 ? granted : chosen).map(videoEntryFromPath).filter(Boolean);
      setSelected((previous) => {
        const map = new Map(previous.map((item) => [item.path, item]));
        entries.forEach((item) => map.set(item.path, item));
        return [...map.values()];
      });
      setNotice(`已加入 ${entries.length} 个视频文件`);
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const pickDirectories = async () => {
    setBusy(true);
    setError('');
    setNotice('');
    try {
      const chosen = await pickUserPaths({
        directory: true,
        sidebarGroup: PICKER_SIDEBAR,
        title: '选择并授权视频目录',
        okText: '确认授权',
      });
      if (chosen.length === 0) {
        setNotice('未选择目录');
        return;
      }
      const granted = await authorizePickerPaths(chosen);
      const directories = granted.length > 0 ? granted : chosen;
      const data = await api('/config');
      setConfig(data);
      setScanRoots((previous) => {
        const merged = [...previous];
        directories.forEach((dir) => {
          if (!merged.includes(dir)) merged.push(dir);
        });
        return merged;
      });
      if (directories[0]) loadDir(directories[0]);
      setNotice(`已授权 ${directories.length} 个目录，请勾选要扫描的目录`);
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const refreshUserFolders = async () => {
    setBusy(true);
    setError('');
    setNotice('');
    try {
      await api('/user-files/refresh', { method: 'POST', body: '{}' });
      const data = await api('/config');
      setConfig(data);
      setNotice('已刷新当前用户的授权目录');
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const runScan = async () => {
    if (scanRoots.length === 0) {
      setError('请先勾选至少一个授权目录');
      return;
    }
    const paths = scanRoots;
    setBusy(true);
    setError('');
    setNotice('');
    try {
      const data = await api('/scan', {
        method: 'POST',
        body: JSON.stringify({
          paths,
          recursive,
          extensions: parseList(extensions),
          minSizeMB: Number(minMB) || 0,
          maxSizeMB: Number(maxMB) || 0,
          excludeKeywords: parseList(excludeKeywords),
        }),
      });
      const files = data.files || [];
      setSelected((previous) => {
        const map = new Map(previous.map((item) => [item.path, item]));
        files.forEach((item) => map.set(item.path, item));
        return [...map.values()];
      });
      setNotice(`扫描完成：找到 ${data.count || 0} 个视频，已合并到选择列表`);
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const changeConcurrency = async (value) => {
    const next = Number(value);
    const previous = concurrency;
    setConcurrency(next);
    setError('');
    setNotice('');
    try {
      const data = await api('/concurrency', {
        method: 'POST',
        body: JSON.stringify({ concurrency: next }),
      });
      setConcurrency(data.concurrency);
      setConfig((current) => ({ ...(current || {}), concurrency: data.concurrency }));
      setNotice(`并发数已设为 ${data.concurrency}`);
    } catch (err) {
      setConcurrency(previous);
      setError(err.message);
    }
  };

  const startConvert = async () => {
    if (selected.length === 0) {
      setError('请先选择或扫描出至少一个视频文件');
      return;
    }
    const builtInError = validateBuiltInCleanup(builtInCleanup);
    if (builtInError) {
      setError(builtInError);
      return;
    }
    setBusy(true);
    setError('');
    setNotice('');
    try {
      const items = selected.map((item) => ({
        source: item.path,
        audioTrack: Number(trackChoice[item.path] || 0),
        subtitleTrack: generateLyrics ? Number(subtitleChoice[item.path] ?? -1) : -1,
      }));
      const data = await api('/tasks', {
        method: 'POST',
        body: JSON.stringify({
          outputDir,
          format,
          bitrateKbps: usesBitrate ? Number(bitrate) || 192 : 0,
          sampleRate: Number(sampleRate) || 0,
          channels: Number(channels) || 0,
          nameFilter,
          builtInCleanup,
          artist,
          generateLyrics,
          items,
        }),
      });
      setNotice(`已入队 ${(data.tasks || []).length} 个任务，输出目录：${outputDir}`);
      setSelected([]);
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const copyPath = async (path) => {
    try {
      await navigator.clipboard.writeText(path);
      setNotice('路径已复制');
      setError('');
    } catch (err) {
      setError('复制失败，请手动选择路径');
    }
  };

  const cancelTask = async (id) => {
    try {
      await api(`/tasks/${encodeURIComponent(id)}/cancel`, { method: 'POST' });
    } catch (err) {
      setError(err.message);
    }
  };

  const cancelAll = async () => {
    try {
      await api('/tasks/cancel-all', { method: 'POST' });
    } catch (err) {
      setError(err.message);
    }
  };

  const clearHistory = async () => {
    const confirmed = window.confirm(
      '清除当前用户的已结束历史？进行中任务和其他用户的记录不会受影响，此操作不可撤销。',
    );
    if (!confirmed) return;
    setBusy(true);
    setError('');
    setNotice('');
    try {
      const data = await api('/tasks/clear-history', { method: 'POST', body: '{}' });
      setTasks(data.tasks || []);
      setNotice(`已清除 ${data.cleared || 0} 条历史记录`);
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const activeCount = tasks.filter((task) => task.status === 'queued' || task.status === 'running').length;
  const finishedCount = tasks.filter((task) =>
    ['done', 'failed', 'canceled'].includes(task.status),
  ).length;
  const runningCount = tasks.filter((task) => task.status === 'running').length;
  const parentPath = parentOf(currentDir);
  const canGoParent = withinAny(parentPath, roots);

  return (
    <div className="app">
      <header className="topbar">
        <div>
          <h1>音轨导出</h1>
          <p>在 NAS 本地批量提取音频，源文件只读，结果自动避免重名</p>
        </div>
        <div className="status-chips">
          <span className="chip">授权目录 {roots.length}</span>
          <span className="chip">FFmpeg {config?.ffmpegReady ? '就绪' : '缺失'}</span>
          <span className="chip">并发 {concurrency || '—'}（运行中 {runningCount}）</span>
          <span className="chip">版本 {config?.version || '—'}</span>
        </div>
      </header>

      {error && <div className="banner error">{error}</div>}
      {notice && <div className="banner notice">{notice}</div>}

      <main className="layout">
        <section className="column">
          <div className="card">
            <div className="card-head">
              <h2>授权目录 / 文件浏览</h2>
              <span className="muted">可原生授权，或浏览已授权目录</span>
            </div>
            <div className="toolbar">
              <button onClick={pickVideoFiles} disabled={busy}>
                选择视频文件
              </button>
              <button onClick={pickDirectories} disabled={busy}>
                选择授权目录
              </button>
              <button onClick={refreshUserFolders} disabled={busy}>
                刷新授权
              </button>
            </div>
            <div className="root-list">
              {roots.length === 0 && (
                <span className="muted">未检测到已授权目录，可点上方“选择授权目录”，或在应用设置中授权。</span>
              )}
              {roots.map((root) => (
                <button key={root} className="root-button" onClick={() => loadDir(root)} title={root}>
                  {basename(root) || root}
                </button>
              ))}
            </div>
            <div className="toolbar">
              <input
                value={currentDir}
                onChange={(event) => setCurrentDir(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') loadDir(currentDir);
                }}
                placeholder="授权目录内的路径"
                spellCheck={false}
              />
              <button onClick={() => loadDir(currentDir)}>打开</button>
              <button disabled={!canGoParent} onClick={() => loadDir(parentPath)}>
                上级
              </button>
            </div>
            <div className="file-list">
              {entries.length === 0 && <div className="empty">此目录中没有可显示的视频或子目录</div>}
              {entries.map((entry) =>
                entry.isDir ? (
                  <button key={entry.path} className="file-row dir" onClick={() => loadDir(entry.path)}>
                    <span className="marker">目录</span>
                    <span className="file-name">{entry.name}</span>
                  </button>
                ) : (
                  <label key={entry.path} className="file-row">
                    <input
                      type="checkbox"
                      checked={selected.some((item) => item.path === entry.path)}
                      onChange={() => toggleFile(entry)}
                    />
                    <span className="file-name">{entry.name}</span>
                    <span className="muted">{formatBytes(entry.size)}</span>
                  </label>
                ),
              )}
            </div>
            <div className="toolbar footer">
              <button onClick={selectVisibleFiles} disabled={entries.length === 0}>
                全选当前视频
              </button>
              <button onClick={clearSelection} disabled={selected.length === 0}>
                清空选择
              </button>
              <span className="muted">已选 {selected.length} 个</span>
            </div>
          </div>

          <div className="card">
            <div className="card-head">
              <h2>目录批量扫描</h2>
              <span className="muted">请勾选要扫描的授权目录（可多选）</span>
            </div>
            <div className="scan-roots">
              {roots.map((root) => (
                <label key={root} className="check-line">
                  <input
                    type="checkbox"
                    checked={scanRoots.includes(root)}
                    onChange={() => toggleScanRoot(root)}
                  />
                  <span title={root}>{basename(root) || root}</span>
                </label>
              ))}
              {roots.length === 0 && <span className="muted">暂无可扫描目录</span>}
            </div>
            <div className="form-grid">
              <label className="field">
                <span>扩展名过滤（留空为全部）</span>
                <input
                  value={extensions}
                  onChange={(event) => setExtensions(event.target.value)}
                  placeholder="mp4,mkv,webm"
                />
              </label>
              <label className="field">
                <span>最小 MB</span>
                <input value={minMB} onChange={(event) => setMinMB(event.target.value)} inputMode="decimal" />
              </label>
              <label className="field">
                <span>最大 MB</span>
                <input value={maxMB} onChange={(event) => setMaxMB(event.target.value)} inputMode="decimal" />
              </label>
              <label className="field field-wide">
                <span>排除关键词（逗号分隔，匹配文件名）</span>
                <input
                  value={excludeKeywords}
                  onChange={(event) => setExcludeKeywords(event.target.value)}
                  placeholder="sample,preview,tmp"
                />
              </label>
            </div>
            <div className="toolbar footer">
              <label className="check-line">
                <input type="checkbox" checked={recursive} onChange={() => setRecursive(!recursive)} />
                <span>包含子目录</span>
              </label>
              <button onClick={runScan} disabled={busy || scanRoots.length === 0}>
                {busy ? '处理中…' : '扫描并加入选择'}
              </button>
            </div>
          </div>
        </section>

        <section className="column">
          <div className="card">
            <div className="card-head">
              <h2>转换设置</h2>
              <span className="muted">歌名只从文件名本地推导</span>
            </div>
            <label className="field">
              <span>输出目录</span>
              <input value={outputDir} onChange={(event) => setOutputDir(event.target.value)} spellCheck={false} />
            </label>
            <div className="preset-block">
              <label className="field preset-field">
                <span>预设</span>
                <select
                  value={presets.some((item) => item.name === presetName) ? presetName : ''}
                  onChange={(event) => applyPreset(event.target.value)}
                >
                  <option value="">自定义 / 选择预设</option>
                  {groupedPresets.map((group) => (
                    <optgroup key={group.label} label={group.label}>
                      {group.items.map((preset) => (
                        <option key={preset.name} value={preset.name} title={preset.description}>
                          {preset.name} · {preset.description}
                        </option>
                      ))}
                    </optgroup>
                  ))}
                </select>
              </label>
              <div className="toolbar preset-actions">
                <button onClick={savePreset} disabled={busy}>
                  保存为预设
                </button>
                <button onClick={deletePreset} disabled={busy || !canDeletePreset}>
                  删除预设
                </button>
              </div>
            </div>
            <div className="form-grid">
              <label className="field">
                <span>输出格式</span>
                <select
                  value={format}
                  onChange={(event) => {
                    setFormat(event.target.value);
                    setPresetName('');
                  }}
                >
                  {Object.entries(FORMAT_LABELS).map(([key, label]) => (
                    <option key={key} value={key}>
                      {label}
                    </option>
                  ))}
                </select>
              </label>
              <label className="field">
                <span>码率 kbps</span>
                <input
                  value={bitrate}
                  onChange={(event) => {
                    setBitrate(event.target.value);
                    setPresetName('');
                  }}
                  disabled={!usesBitrate}
                  inputMode="numeric"
                />
              </label>
              <label className="field">
                <span>采样率</span>
                <select
                  value={sampleRate}
                  onChange={(event) => {
                    setSampleRate(Number(event.target.value));
                    setPresetName('');
                  }}
                >
                  {SAMPLE_RATE_OPTIONS.map((value) => (
                    <option key={value} value={value}>
                      {value === 0 ? '保持源' : `${value} Hz`}
                    </option>
                  ))}
                </select>
              </label>
              <label className="field">
                <span>声道</span>
                <select
                  value={channels}
                  onChange={(event) => {
                    setChannels(Number(event.target.value));
                    setPresetName('');
                  }}
                >
                  {CHANNEL_OPTIONS.map((option) => (
                    <option key={option.value} value={option.value}>
                      {option.label}
                    </option>
                  ))}
                </select>
              </label>
              <label className="field">
                <span>并发数</span>
                <select
                  value={concurrency || minConcurrency}
                  onChange={(event) => changeConcurrency(event.target.value)}
                >
                  {Array.from({ length: maxConcurrency - minConcurrency + 1 }, (_, index) => minConcurrency + index).map(
                    (value) => (
                      <option key={value} value={value}>
                        {value}
                      </option>
                    ),
                  )}
                </select>
              </label>
            </div>
            <label className="field field-wide">
              <span>输出名过滤词（分号分隔，* 表示任意单个字符；新增词最先处理）</span>
              <textarea
                rows={3}
                value={nameFilter}
                onChange={(event) => setNameFilter(event.target.value)}
                spellCheck={false}
              />
            </label>
            <details className="advanced-filter builtin-filter">
              <summary>高级：正则表达式（内置规则可改，可追加自定义规则；默认折叠）</summary>
              <div className="builtin-hint">
                分号分隔，按顺序删除，忽略大小写；留空则关闭这一层清洗。修改后选中列表实时刷新。
              </div>
              <textarea
                rows={5}
                value={builtInCleanup}
                onChange={(event) => setBuiltInCleanup(event.target.value)}
                spellCheck={false}
              />
              <button
                type="button"
                className="link reset-builtin"
                onClick={() => setBuiltInCleanup(config?.defaultBuiltInCleanup ?? DEFAULT_BUILTIN_CLEANUP)}
              >
                恢复默认
              </button>
            </details>
            <label className="field field-wide">
              <span>艺术家（可选，批量统一写入 artist 标签）</span>
              <input
                value={artist}
                onChange={(event) => setArtist(event.target.value)}
                placeholder="留空则保留源文件艺术家"
              />
            </label>
            <label className="checkbox-field">
              <input
                type="checkbox"
                checked={generateLyrics}
                onChange={(event) => {
                  setGenerateLyrics(event.target.checked);
                  setPresetName('');
                }}
              />
              <span>生成同名 .lrc 歌词（字幕可在下方逐文件选择）</span>
            </label>
            {hasBitmapSubtitle && (
              <div className="banner notice">检测到图像字幕（如 XSUB / PGS / DVD），无法转成歌词，已在字幕选项中禁用。</div>
            )}
            <div className="selected-list">
              {selected.length === 0 && <div className="empty">尚未选择视频文件</div>}
              {selected.map((item) => {
                const info = probeInfo[item.path] || {};
                const audioTracks = info.audioTracks || [];
                const subtitleTracks = info.subtitleTracks || [];
                const showTrackSelect = audioTracks.length > 1;
                const showSubtitleSelect = generateLyrics && (info.hasSidecar || subtitleTracks.length > 0);
                return (
                  <div key={item.path} className="selected-row">
                    <div className="selected-name" title={item.path}>
                      {previewNames[item.path] || item.title || basename(item.path)}
                    </div>
                    <div className="selected-controls">
                      {showTrackSelect && (
                        <select
                          value={trackChoice[item.path] || '0'}
                          onChange={(event) =>
                            setTrackChoice((previous) => ({ ...previous, [item.path]: event.target.value }))
                          }
                          title="音轨"
                        >
                          {audioTracks.map((track, index) => (
                            <option key={index} value={String(index)}>
                              {trackOptionLabel(track, audioTracks, '音轨', index)}
                            </option>
                          ))}
                        </select>
                      )}
                      {showSubtitleSelect && (
                        <select
                          value={subtitleChoice[item.path] ?? '-1'}
                          onChange={(event) =>
                            setSubtitleChoice((previous) => ({ ...previous, [item.path]: event.target.value }))
                          }
                          title="歌词字幕"
                        >
                          <option value="-1">不生成歌词</option>
                          {info.hasSidecar && <option value="0">同名字幕</option>}
                          {subtitleTracks.map((track, index) => (
                            <option key={index} value={String(index + 1)} disabled={track.isBitmap}>
                              {trackOptionLabel(track, subtitleTracks, '字幕', index)}
                              {track.isBitmap ? '（图像字幕，不支持）' : ''}
                            </option>
                          ))}
                        </select>
                      )}
                    </div>
                    <button className="link" onClick={() => toggleFile(item)}>
                      移除
                    </button>
                  </div>
                );
              })}
            </div>
            <div className="toolbar footer">
              <span className="muted">{probing ? '正在探测媒体信息…' : `已选 ${selected.length} 个文件`}</span>
              <button className="primary" onClick={startConvert} disabled={busy || selected.length === 0}>
                {busy ? '提交中…' : '开始转换'}
              </button>
            </div>
          </div>

          <div className="card">
            <div className="card-head">
              <h2>任务队列与历史</h2>
              <div className="head-actions">
                <span className="muted">
                  最近 {historyLimit} 条 · 历史 {finishedCount} · 进行中 {activeCount}
                </span>
                <button onClick={clearHistory} disabled={busy || finishedCount === 0}>
                  清除历史
                </button>
                <button onClick={cancelAll} disabled={activeCount === 0}>
                  取消全部
                </button>
              </div>
            </div>
            <div className="task-list">
              {tasks.length === 0 && <div className="empty">暂无任务</div>}
              {tasks.map((task) => (
                <div key={task.id} className={`task-row ${task.status}`}>
                  <div className="task-main">
                    <div className="task-title" title={task.source}>
                      {task.title || basename(task.source)}
                    </div>
                    <div className="task-meta">
                      <span className={`status ${task.status}`}>{STATUS_LABELS[task.status] || task.status}</span>
                      <span className="muted">{task.format.toUpperCase()}</span>
                      <span className="muted">
                        {Math.round((task.progress || 0) * 100)}%
                      </span>
                    </div>
                    {task.output && (
                      <div className="result-row" title={task.output}>
                        <span className="task-output">音频：{task.output}</span>
                        <a className="link" href={`${API_BASE}/files?path=${encodeURIComponent(task.output)}`} download>
                          下载
                        </a>
                        <button className="link" onClick={() => copyPath(task.output)}>
                          复制路径
                        </button>
                      </div>
                    )}
                    {task.lyrics && (
                      <div className="result-row muted" title={task.lyrics}>
                        <span className="task-output">歌词：{task.lyrics}</span>
                        <a className="link" href={`${API_BASE}/files?path=${encodeURIComponent(task.lyrics)}`} download>
                          下载
                        </a>
                        <button className="link" onClick={() => copyPath(task.lyrics)}>
                          复制路径
                        </button>
                      </div>
                    )}
                    {task.error && <div className="task-error">{task.error}</div>}
                  </div>
                  <div className="task-progress">
                    <div className="bar">
                      <div style={{ width: `${Math.round((task.progress || 0) * 100)}%` }} />
                    </div>
                    {(task.status === 'queued' || task.status === 'running') && (
                      <button className="link" onClick={() => cancelTask(task.id)}>
                        取消
                      </button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          </div>
        </section>
      </main>
    </div>
  );
}
