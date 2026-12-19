import { describe, it, expect, vi, beforeEach } from 'vitest';
import { extractInteractiveElements, extractContent } from '../src/content/extractor';
import { clickElement, fillInput, scroll, browserHistory, getCurrentUrl } from '../src/content/interactor';

function mockVisibleRect(el: Element, visible = true) {
  vi.spyOn(el, 'getBoundingClientRect').mockReturnValue({
    width: visible ? 100 : 0,
    height: visible ? 30 : 0,
    top: 0,
    left: 0,
    right: visible ? 100 : 0,
    bottom: visible ? 30 : 0,
    x: 0,
    y: 0,
    toJSON: () => ({}),
  } as DOMRect);
}

describe('extractor', () => {
  beforeEach(() => {
    document.body.innerHTML = '';
    vi.restoreAllMocks();
  });

  it('extracts visible interactive elements and assigns data-copilot-id', () => {
    document.body.innerHTML = `
      <button id="submit-btn">Submit</button>
      <input type="text" aria-label="Search box" />
      <button id="hidden-btn">Hidden</button>
    `;

    const buttons = document.querySelectorAll('button');
    const input = document.querySelector('input')!;
    mockVisibleRect(buttons[0], true);
    mockVisibleRect(input, true);
    mockVisibleRect(buttons[1], false);

    const parsed = JSON.parse(extractInteractiveElements());
    expect(parsed).toHaveLength(2);
    expect(parsed[0]).toMatchObject({ id: 'submit-btn', tag: 'button' });
    expect(parsed[1]).toMatchObject({ id: 'copilot-el-1', tag: 'input', text: 'Search box', type: 'text' });
    expect(input.getAttribute('data-copilot-id')).toBe('copilot-el-1');
  });

  it('caps extracted elements at 60 and truncates long labels', () => {
    const longLabel = 'x'.repeat(80);
    document.body.innerHTML = Array.from({ length: 75 }, (_, i) =>
      `<button aria-label="${i === 0 ? longLabel : `Btn ${i}`}"> </button>`
    ).join('');

    document.querySelectorAll('button').forEach((btn) => mockVisibleRect(btn, true));

    const parsed = JSON.parse(extractInteractiveElements());
    expect(parsed).toHaveLength(60);
    expect(parsed[0].text.length).toBeLessThanOrEqual(51);
  });

  it('extracts body text up to 5000 characters', () => {
    const longText = 'a'.repeat(6000);
    Object.defineProperty(document.body, 'innerText', {
      configurable: true,
      value: longText,
    });

    const content = extractContent();
    expect(content).toHaveLength(5000);
  });
});

describe('interactor', () => {
  beforeEach(() => {
    document.body.innerHTML = '';
    vi.restoreAllMocks();
  });

  it('clicks an element by data-copilot-id and throws if missing', () => {
    document.body.innerHTML = `<button data-copilot-id="btn-1">Go</button>`;
    const btn = document.querySelector('button')!;
    const onClick = vi.fn();
    btn.addEventListener('click', onClick);

    expect(clickElement('btn-1')).toBe('Clicked element btn-1');
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(() => clickElement('missing-id')).toThrow('Element with id missing-id not found');
  });

  it('fills an input and dispatches input and change events', () => {
    document.body.innerHTML = `<input id="email" type="email" />`;
    const input = document.getElementById('email') as HTMLInputElement;
    const onInput = vi.fn();
    const onChange = vi.fn();
    input.addEventListener('input', onInput);
    input.addEventListener('change', onChange);

    expect(fillInput('email', 'user@example.com')).toBe('Filled input email with value');
    expect(input.value).toBe('user@example.com');
    expect(onInput).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(() => fillInput('missing', 'val')).toThrow('Input with id missing not found');
  });

  it('handles scroll, history, and current URL', () => {
    const scrollBySpy = vi.spyOn(window, 'scrollBy').mockImplementation(() => {});
    const scrollToSpy = vi.spyOn(window, 'scrollTo').mockImplementation(() => {});
    const backSpy = vi.spyOn(window.history, 'back').mockImplementation(() => {});

    expect(scroll('down')).toBe('Scrolled down');
    expect(scrollBySpy).toHaveBeenCalled();

    expect(scroll('top')).toBe('Scrolled top');
    expect(scrollToSpy).toHaveBeenCalledWith(0, 0);

    expect(browserHistory('back')).toBe('Navigating back');
    expect(backSpy).toHaveBeenCalledTimes(1);

    expect(getCurrentUrl()).toBe(window.location.href);
  });
});
