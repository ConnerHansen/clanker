import { describe, it, expect } from 'vitest';
import { ResponseCell } from './response-cell';

describe('ResponseCell', () => {
  it('marks the first tool block as chain-first and the last as chain-last', () => {
    const cell = new ResponseCell();
    cell.begin();

    const a = document.createElement('div');
    const b = document.createElement('div');
    const c = document.createElement('div');

    cell.insertToolBlock(a);
    cell.insertToolBlock(b);
    cell.insertToolBlock(c);

    expect(a.classList.contains('chain-first')).toBe(true);
    expect(a.classList.contains('chain-last')).toBe(false);
    expect(b.classList.contains('chain-first')).toBe(false);
    expect(b.classList.contains('chain-last')).toBe(false);
    expect(c.classList.contains('chain-first')).toBe(false);
    expect(c.classList.contains('chain-last')).toBe(true);
  });

  it('single block gets both chain-first and chain-last', () => {
    const cell = new ResponseCell();
    cell.begin();

    const a = document.createElement('div');
    cell.insertToolBlock(a);

    expect(a.classList.contains('chain-first')).toBe(true);
    expect(a.classList.contains('chain-last')).toBe(true);
  });

  it('removing the middle block re-flows chain classes', () => {
    const cell = new ResponseCell();
    cell.begin();

    const a = document.createElement('div');
    const b = document.createElement('div');
    const c = document.createElement('div');

    cell.insertToolBlock(a);
    cell.insertToolBlock(b);
    cell.insertToolBlock(c);

    cell.removeToolBlock(b);

    expect(a.classList.contains('chain-first')).toBe(true);
    expect(a.classList.contains('chain-last')).toBe(false);
    expect(c.classList.contains('chain-first')).toBe(false);
    expect(c.classList.contains('chain-last')).toBe(true);
  });
});
