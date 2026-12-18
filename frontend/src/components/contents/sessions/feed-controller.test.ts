import { describe, it, expect, beforeEach, vi } from 'vitest';

// The controller imports the real AppSettings observables; stub them so tests
// can push events through the same pipeline without a backend.
const listeners: Record<string, ((arg: any) => void)[]> = {};

vi.mock('@services/app-settings', () => ({
  AppSettings: {
    inputMode: 0,
    model: 'test-model',
    observables: {
      onSessionLoaded: {
        subscribe: (fn: any) => {
          (listeners.onSessionLoaded = listeners.onSessionLoaded ?? []).push(fn);
          return { unsubscribe: () => {} };
        },
      },
      onPromptRequested: {
        subscribe: (fn: any) => {
          (listeners.onPromptRequested = listeners.onPromptRequested ?? []).push(fn);
          return { unsubscribe: () => {} };
        },
      },
      onAgentMessage: {
        subscribe: (fn: any) => {
          (listeners.onAgentMessage = listeners.onAgentMessage ?? []).push(fn);
          return { unsubscribe: () => {} };
        },
      },
      onToolStart: {
        subscribe: (fn: any) => {
          (listeners.onToolStart = listeners.onToolStart ?? []).push(fn);
          return { unsubscribe: () => {} };
        },
      },
      onToolCall: {
        subscribe: (fn: any) => {
          (listeners.onToolCall = listeners.onToolCall ?? []).push(fn);
          return { unsubscribe: () => {} };
        },
      },
      onCompaction: {
        subscribe: (fn: any) => {
          (listeners.onCompaction = listeners.onCompaction ?? []).push(fn);
          return { unsubscribe: () => {} };
        },
      },
      onUserMessage: {
        subscribe: (fn: any) => {
          (listeners.onUserMessage = listeners.onUserMessage ?? []).push(fn);
          return { unsubscribe: () => {} };
        },
      },
    },
  },
  InputMode: { PROMPT: 0, TERM: 1 },
  requestView: vi.fn(),
}));

vi.mock('@wails/main/App', () => ({
  Prompt: vi.fn(),
}));

vi.mock('@wails/models', () => ({
  data: {
    Session: class {},
    Message: class {},
  },
}));

import { FeedController } from './feed-controller';

function clickSessionLoaded(sessionId: number, messages: any[] = []) {
  (listeners.onSessionLoaded ?? []).forEach(fn => fn({ session: { id: sessionId, name: 'Test' }, messages }));
}

function emitAgent(msg: { thinking?: boolean; data: string; eol?: boolean; session_id?: number }) {
  (listeners.onAgentMessage ?? []).forEach(fn => fn({ thinking: false, eol: false, ...msg }));
}

function emitToolStart(id: string, name: string, session_id?: number) {
  (listeners.onToolStart ?? []).forEach(fn => fn({ id, name, arguments: {}, session_id }));
}

function emitToolCall(id: string, name: string, success = true, session_id?: number) {
  (listeners.onToolCall ?? []).forEach(fn => fn({ id, name, success, session_id }));
}

function emitEOL(session_id: number) {
  (listeners.onAgentMessage ?? []).forEach(fn => fn({ thinking: false, data: '', eol: true, session_id }));
}

describe('FeedController', () => {
  beforeEach(() => {
    for (const k of Object.keys(listeners)) delete listeners[k];
    document.body.innerHTML = '';
  });

  it('renders stored user + assistant messages, inserts a fresh input', () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const controller = new FeedController(container);
    controller.run();

    clickSessionLoaded(1, [
      { Source: 'user', Contents: 'hi' },
      { Source: 'assistant', Contents: 'hello there' },
    ]);

    expect(container.querySelectorAll('.user-input').length).toBeGreaterThanOrEqual(2);
    expect(container.querySelector('.response-cell')?.textContent).toContain('hello there');
  });

  it('routes live events to the active session only', () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const controller = new FeedController(container);
    controller.run();

    clickSessionLoaded(1, []);

    emitAgent({ data: 'answer for session 1', session_id: 1 });
    emitAgent({ data: 'answer for session 2', session_id: 2 });

    const text = container.textContent ?? '';
    expect(text).toContain('answer for session 1');
    expect(text).not.toContain('answer for session 2');
    emitEOL(1);
  });

  it('skips empty thinking cells and drops empty responses', async () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const controller = new FeedController(container);
    controller.run();

    clickSessionLoaded(1, []);

    // No thinking ever arrives; only tool calls flow.
    emitToolStart('t1', 'read', 1);
    emitToolCall('t1', 'read', true, 1);
    emitEOL(1);

    // Tool block renders; no empty thinking/response cells survive.
    expect(container.querySelectorAll('.tool-call-block').length).toBe(1);
    expect(container.querySelector('.thinking-cell:not(.hidden)')).toBeNull();
    expect(container.textContent ?? '').not.toContain('TThought');
  });

  it('keeps a configured thinking cell collapsed after EOL', () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const controller = new FeedController(container);
    controller.run();

    clickSessionLoaded(1, []);

    emitAgent({ thinking: true, data: 'pondering...', session_id: 1 });
    emitEOL(1);

    const thinking = container.querySelector('.thinking-cell:not(.hidden)');
    expect(thinking).not.toBeNull();
    expect(container.querySelector('.thinking-output')?.classList.contains('hidden')).toBe(true);
  });

  it('shows tool call block with no MD/copy header buttons', () => {
    const container = document.createElement('div');
    document.body.appendChild(container);
    const controller = new FeedController(container);
    controller.run();

    clickSessionLoaded(1, []);
    emitToolStart('t1', 'read', 1);
    emitToolCall('t1', 'read', true, 1);

    const block = container.querySelector('.tool-call-block');
    expect(block).not.toBeNull();
    expect(block!.querySelector('.view-toggle')).toBeNull();
    expect(block!.querySelector('.copy-btn')).toBeNull();
    expect(block!.querySelector('.replay-btn')).toBeNull();
  });
});
