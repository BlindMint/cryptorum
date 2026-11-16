export type SchedulePreset = 'daily' | 'weekly' | 'hours' | 'custom';
export type ScheduleFields = { preset: SchedulePreset; time: string; weekday: string; hours: string; cron: string };

export function scheduleFields(cron: string): ScheduleFields {
	const fields: ScheduleFields = { preset: 'custom', time: '04:00', weekday: '0', hours: '6', cron };
	let match = cron.trim().match(/^(\d+) (\d+) \* \* (\*|[0-6])$/);
	if (match && +match[1] < 60 && +match[2] < 24) {
		fields.preset = match[3] === '*' ? 'daily' : 'weekly';
		fields.time = `${match[2].padStart(2, '0')}:${match[1].padStart(2, '0')}`;
		if (match[3] !== '*') fields.weekday = match[3];
	} else {
		match = cron.trim().match(/^0 \*\/(1|2|3|4|6|8|12) \* \* \*$/);
		if (match) { fields.preset = 'hours'; fields.hours = match[1]; }
	}
	return fields;
}

export function scheduleCron(fields: ScheduleFields): string {
	if (fields.preset === 'custom') return fields.cron.trim();
	if (fields.preset === 'hours') return `0 */${fields.hours} * * *`;
	const [hour, minute] = fields.time.split(':').map(Number);
	if (!fields.time || !Number.isInteger(hour) || !Number.isInteger(minute)) return '';
	return `${minute} ${hour} * * ${fields.preset === 'weekly' ? fields.weekday : '*'}`;
}
