// Badge colors are independent of the app surface: they sit over cover art.
// Choose the stronger contrast rather than assuming white text fits every hue.
export function coverBadgeTextColor(background: string): '#000000' | '#ffffff' {
	const hex = background.replace(/^#/, '');
	if (!/^[\da-f]{6}$/i.test(hex)) return '#ffffff';
	const channels = [0, 2, 4].map(offset => {
		const value = parseInt(hex.slice(offset, offset + 2), 16) / 255;
		return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
	});
	const luminance = channels[0] * 0.2126 + channels[1] * 0.7152 + channels[2] * 0.0722;
	const whiteContrast = 1.05 / (luminance + 0.05);
	const blackContrast = (luminance + 0.05) / 0.05;
	return whiteContrast >= blackContrast ? '#ffffff' : '#000000';
}
