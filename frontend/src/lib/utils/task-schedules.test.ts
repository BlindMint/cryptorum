import { describe, expect, it } from 'vitest';
import { scheduleFields, scheduleCron } from './task-schedules';

describe('scheduled task presets', () => {
	it.each(['0 4 * * *', '30 23 * * 5', '0 */6 * * *', '*/15 8-17 * * 1-5', '0 3 1 * *', '0 4 * * SUN', ''])('preserves existing schedules: %s', cron => {
		expect(scheduleCron(scheduleFields(cron))).toBe(cron);
	});
	it('uses server-local calendar fields and does not convert browser time zones', () => {
		expect(scheduleCron({ ...scheduleFields(''), preset: 'weekly', time: '02:15', weekday: '6' })).toBe('15 2 * * 6');
	});
	it('keeps the custom expression when switching presets and rejects an empty time', () => {
		const fields = scheduleFields('*/15 * * * *');
		expect(scheduleCron({ ...fields, preset: 'daily', time: '' })).toBe('');
		expect(scheduleCron({ ...fields, preset: 'custom' })).toBe('*/15 * * * *');
	});
});
