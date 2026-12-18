import { describe, expect, it } from 'vitest';
import { deviceText, suggestUsername } from './access';

describe('suggestUsername', () => {
  it('keeps only what the hub allows', () => {
    expect(suggestUsername('Ana')).toBe('ana');
    expect(suggestUsername('Zoë van Dam')).toBe('zoevandam');
    expect(suggestUsername('דנה')).toBe('');
    expect(suggestUsername('x'.repeat(80))).toHaveLength(64);
  });
});

describe('deviceText', () => {
  it('names the browser and the system', () => {
    expect(
      deviceText(
        'Mozilla/5.0 (Linux; Android 16; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36',
      ),
    ).toBe('Chrome, Android');
    expect(
      deviceText(
        'Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Mobile/15E148 Safari/604.1',
      ),
    ).toBe('Safari, iPhone');
    expect(deviceText('Mozilla/5.0 (Windows NT 10.0) Chrome/140 Safari/537 Edg/140')).toBe(
      'Edge, Windows',
    );
  });
  it('says so when it knows neither', () => {
    expect(deviceText('curl/8')).toBe('Unknown device');
    expect(deviceText(undefined)).toBe('Unknown device');
  });
});
