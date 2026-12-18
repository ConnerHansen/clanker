import { AppSettings, InputMode, ToolCallEvent, ToolStartInfo, requestView } from '@services/app-settings';
import { data } from '@wails/models';
import { Prompt } from '@wails/main/App';
import { ThinkingCell } from './thinking-cell/thinking-cell';
import { ResponseCell } from './response-cell/response-cell';
import { ToolCallBlock } from './tool-call-block/tool-call-block';
import { ToolChainBlock } from './tool-chain-block/tool-chain-block';
import { UserInput } from './user-input/user-input';

export interface FeedSessionState {
  session: data.Session;
  messages: data.Message[];
  // Live cells accumulated for the in-progress turn; flushed on EOL.
  liveCells: HTMLElement[];
  currentThinking?: ThinkingCell;
  currentResponse?: ResponseCell;
  pendingToolBlocks: Map<string, ToolCallBlock>;
}

// FeedController owns the single global subscription to the agent event
// streams and routes events to the correct session view. Non-active sessions
// keep a lightweight in-memory buffer of their cells so switching back
// renders the latest turn; the buffer is flushed on EOL.
export class FeedController {
  private feeds = new Map<number, FeedSessionState>();
  private activeSessionId: number | undefined;
  private currentInput: UserInput | undefined;
  private container: HTMLDivElement;

  constructor(container: HTMLDivElement) {
    this.container = container;
  }

  run() {
    AppSettings.observables.onSessionLoaded.subscribe(payload => {
      this.activeSessionId = payload.session.id;
      this.renderFromStored(payload);
      // Only now (async, after Main has subscribed) can we safely request the
      // view — the eager call during construction races the subscription.
      requestView(this.container);
    });

    AppSettings.observables.onPromptRequested.subscribe(prompt => {
      const active = this.getActive();
      if (AppSettings.inputMode === InputMode.PROMPT && active) {
        this.ensureTurnStarted(active);
        Prompt(prompt, AppSettings.model);
      }
      if (this.currentInput?.isEditable() == false) {
        this.addFreshInput();
      }
    });

    AppSettings.observables.onAgentMessage.subscribe(msg => {
      const feed = this.feedFor(msg.session_id);
      if (!feed) return;
      this.handleAgentMessage(feed, msg);
    });

    AppSettings.observables.onToolStart.subscribe((info: ToolStartInfo) => {
      const feed = this.feedFor(info.session_id);
      if (!feed) return;
      this.handleToolStart(feed, info);
    });

    AppSettings.observables.onToolCall.subscribe((event: ToolCallEvent) => {
      const feed = this.feedFor(event.session_id);
      if (!feed) return;
      this.handleToolCall(feed, event);
    });

    AppSettings.observables.onCompaction.subscribe(event => {
      this.appendUserBubble(event.session_id, event.message);
    });

    AppSettings.observables.onUserMessage.subscribe(event => {
      this.appendUserBubble(event.session_id, event.message);
    });
  }

  private feedFor(sessionId?: number): FeedSessionState | undefined {
    if (sessionId === undefined || sessionId === null) return undefined;
    return this.feeds.get(sessionId);
  }

  private getActive(): FeedSessionState | undefined {
    if (this.activeSessionId === undefined) return undefined;
    return this.feeds.get(this.activeSessionId);
  }

  private ensureTurnStarted(feed: FeedSessionState) {
    if (!feed.currentThinking) {
      const t = new ThinkingCell();
      feed.currentThinking = t;
      feed.liveCells.push(t.component());
      if (feed.session.id === this.activeSessionId) this.insertLive(t.component());
    }
    if (!feed.currentResponse) {
      const r = new ResponseCell();
      r.begin();
      feed.currentResponse = r;
      feed.liveCells.push(r.component());
      if (feed.session.id === this.activeSessionId) this.insertLive(r.component());
    }
  }

  private appendUserBubble(sessionId: number | undefined, message: string) {
    const feed = this.feedFor(sessionId);
    if (!feed) return;
    const input = new UserInput({ Source: 'user', Contents: message } as data.Message);
    feed.liveCells.push(input.component());
    if (feed.session.id === this.activeSessionId) {
      this.container.insertBefore(input.component(), this.currentInput?.component() ?? null);
    }
  }

  private handleAgentMessage(feed: FeedSessionState, msg: { thinking: boolean; data: string; eol: boolean; session_id?: number }) {
    if (msg.eol) {
      this.flushLive(feed);
      return;
    }
    this.ensureTurnStarted(feed);
    if (msg.thinking) {
      feed.currentThinking?.append(msg.data);
    } else {
      feed.currentResponse?.append(msg.data);
    }
  }

  private handleToolStart(feed: FeedSessionState, info: ToolStartInfo) {
    const block = new ToolCallBlock(info.name, info.arguments);
    if (info.id) {
      feed.pendingToolBlocks.set(info.id, block);
      block.component().setAttribute('data-tool-id', info.id);
    }
    if (feed.currentResponse) {
      feed.currentResponse.insertToolBlock(block.component());
    } else {
      feed.liveCells.push(block.component());
      if (feed.session.id === this.activeSessionId) this.insertLive(block.component());
    }
  }

  private handleToolCall(feed: FeedSessionState, event: ToolCallEvent) {
    const block = event.id ? feed.pendingToolBlocks.get(event.id) : undefined;
    if (block) {
      this.markBlockComplete(block, event.success, event.resultPreview);
      feed.pendingToolBlocks.delete(event.id);
      feed.currentResponse?.tryCollapse();
      return;
    }
    const late = new ToolCallBlock(event.name, event.arguments);
    if (event.id) late.component().setAttribute('data-tool-id', event.id);
    this.markBlockComplete(late, event.success, event.resultPreview);
    if (feed.currentResponse) {
      feed.currentResponse.insertToolBlock(late.component());
      feed.currentResponse.tryCollapse();
    } else {
      feed.liveCells.push(late.component());
      if (feed.session.id === this.activeSessionId) this.insertLive(late.component());
    }
  }

  private markBlockComplete(block: ToolCallBlock, success: boolean, resultPreview?: string) {
    block.complete(success, resultPreview);
    block.component().classList.remove('pending');
    block.component().classList.add('completed', success ? 'ok' : 'failed');
  }


  // Wrap completed tool blocks in a ToolChainBlock when there are >=2.
  private wrapAsChain(blocks: { name: string; success: boolean; element: HTMLElement }[]): HTMLElement[] {
    if (blocks.length < 2) return blocks.map(b => b.element);
    const chain = new ToolChainBlock(blocks.map(b => ({ name: b.name, success: b.success, element: b.element })));
    return [chain.component()];
  }

  private flushLive(feed: FeedSessionState) {
    feed.currentThinking?.finalize();
    feed.currentResponse?.finalize();
    feed.liveCells = feed.liveCells.filter(el => {
      if (el instanceof HTMLElement && el.classList.contains('thinking-cell')) {
        const inner = el.querySelector('.thinking-output');
        if (!inner || (inner.textContent ?? '').trim() === '') {
          el.remove();
          return false;
        }
      }
      if (el instanceof HTMLElement && el.classList.contains('response-cell')) {
        const response = el.querySelector('.response');
        const hasTools = !!el.querySelector('.tool-call-block');
        const hasBody = response && (response.textContent ?? '').trim() !== '';
        if (!hasTools && !hasBody) {
          el.remove();
          return false;
        }
      }
      return true;
    });
    feed.currentThinking = undefined;
    feed.currentResponse = undefined;
    feed.pendingToolBlocks.clear();
    feed.liveCells = this.postProcessLiveCells(feed.liveCells);
  }

  private postProcessLiveCells(cells: HTMLElement[]): HTMLElement[] {
    // Flatten chains of standalone tool-call-block divs: a run of >=2 consecutive
    // bare tool blocks (not nested inside a response cell) collapses into one
    // ToolChainBlock. Blocks nested inside a response cell are left alone
    // (the response cell handles its chain visually).
    const out: HTMLElement[] = [];
    let run: { name: string; success: boolean; element: HTMLElement }[] = [];
    const flush = () => {
      if (run.length >= 2) {
        out.push(...this.wrapAsChain(run));
      } else {
        out.push(...run.map(r => r.element));
      }
      run = [];
    };
    for (const cell of cells) {
      if (cell.classList.contains('tool-call-block')) {
        const success = cell.classList.contains('ok');
        const nameEl = cell.querySelector('.tc-title');
        const name = (nameEl?.textContent || '').replace(/^Tool:\s*/, '').trim();
        run.push({ name, success, element: cell });
        continue;
      }
      flush();
      out.push(cell);
    }
    flush();
    return out;
  }

  private renderFromStored(payload: { session: data.Session; messages: data.Message[] }) {
    let feed = this.feeds.get(payload.session.id);
    if (!feed) {
      feed = {
        session: payload.session,
        messages: payload.messages,
        liveCells: [],
        pendingToolBlocks: new Map(),
      };
      this.feeds.set(payload.session.id, feed);
    } else {
      feed.session = payload.session;
      feed.messages = payload.messages;
    }

    this.container.innerHTML = '';

    // Render stored messages; consecutive tool rows are grouped into a single
    // response cell (chained tool blocks) so the first/last margins apply.
    const rendered = this.renderStoredMessages(payload.messages ?? []);
    for (const c of rendered) this.container.appendChild(c);

    for (const c of feed.liveCells) {
      this.container.appendChild(c);
    }

    this.addFreshInput();
  }

  private renderStoredMessages(messages: data.Message[]): HTMLElement[] {
    const out: HTMLElement[] = [];
    let pendingCell: ResponseCell | undefined;

    const flushCell = () => {
      if (!pendingCell) return;
      pendingCell.finalizeStored();
      if (pendingCell.hasContent()) out.push(pendingCell.component());
      pendingCell = undefined;
    };

    for (const message of messages) {
      const isToolRow = message.Source === 'tool' && parseStoredToolRow(message.Contents) !== null;
      const isAssistantWithTools = message.Source === 'assistant' && message.ToolCalls && message.ToolCalls.length > 0;

      if (isToolRow || isAssistantWithTools) {
        // Tool-call turn: appended to the current chained response cell.
        // The assistant row that requested tools carries no visible body — its
        // tool blocks render in the same cell below it.
        if (!pendingCell) {
          pendingCell = new ResponseCell();
          pendingCell.begin();
        }
        this.renderStoredMessage(message, pendingCell);
        continue;
      }
      flushCell();
      const cells = this.renderStoredMessage(message);
      for (const c of cells) out.push(c);
    }
    flushCell();
    return out;
  }

  private renderStoredMessage(message: data.Message, targetCell?: ResponseCell): HTMLElement[] {
    const out: HTMLElement[] = [];
    if (message.Source === 'user') {
      const input = new UserInput(message);
      out.push(input.component());
      return out;
    }
    if (message.Source === 'tool') {
      const toolRow = parseStoredToolRow(message.Contents);
      if (toolRow) {
        let preview = message.Summary || '';
        if (!preview && typeof toolRow.result === 'string' && toolRow.result.trim() !== '') {
          const clipped = toolRow.result.replace(/\s+/g, ' ').trim();
          preview = clipped.length > 200 ? clipped.slice(0, 199) + '…' : clipped;
        }
        const block = new ToolCallBlock(toolRow.name, toolRow.params);
        if (toolRow.id) block.component().setAttribute('data-tool-id', toolRow.id);
        this.markBlockComplete(block, toolRow.success !== false, preview);
        if (targetCell) {
          targetCell.insertToolBlock(block.component());
        } else {
          out.push(block.component());
        }
        return out;
      }
      const cell = new ResponseCell();
      cell.setRawText(clip(message.Contents, 200));
      cell.finalizeStored();
      if (cell.hasBody()) out.push(cell.component());
      return out;
    }
    // assistant row: text body only; requested tool calls render via the
    // following tool rows into the same cell.
    const cell = targetCell ?? new ResponseCell();
    if (message.Contents && message.Contents.trim() !== '') {
      cell.setBody(message.Contents);
    }
    if (!targetCell && cell.hasBody()) out.push(cell.component());
    return out;
  }

  private addFreshInput() {
    if (this.currentInput) {
      this.currentInput.destroy();
      this.currentInput = undefined;
    }
    const input = new UserInput();
    this.currentInput = input;
    this.container.appendChild(input.component());
    input.component().focus();
  }

  private insertLive(el: HTMLElement) {
    this.container.insertBefore(el, this.currentInput?.component() ?? null);
  }

  destroy() {
    this.currentInput?.destroy();
  }
}

function parseStoredToolRow(contents: string): StoredToolRow | null {
  if (!contents) return null;
  try {
    const obj = JSON.parse(contents);
    if (obj && typeof obj === 'object' && typeof obj.name === 'string') {
      return obj as StoredToolRow;
    }
  } catch {
    // Not the tool envelope shape.
  }
  return null;
}

interface StoredToolRow {
  id?: string;
  name: string;
  success?: boolean;
  params?: Record<string, any>;
  result?: any;
}

function clip(text: string, max: number): string {
  const clipped = (text || '').replace(/\s+/g, ' ').trim();
  return clipped.length > max ? clipped.slice(0, max - 1) + '…' : clipped;
}
