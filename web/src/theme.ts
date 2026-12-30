import { createDarkTheme, createLightTheme } from '@fluentui/react-components';
import type { BrandVariants } from '@fluentui/react-components';

const brand: BrandVariants = {
  10: '#10170b', 20: '#172510', 30: '#23391a', 40: '#304f22', 50: '#3e652b', 60: '#4f7d37',
  70: '#619547', 80: '#74ad58', 90: '#8cc26c', 100: '#a5d67e', 110: '#c5ee86', 120: '#ceef9f',
  130: '#daf3b7', 140: '#e5f7cd', 150: '#eefae0', 160: '#f6fcec',
};
const common = {
  fontFamilyBase: '"Geist Variable", "Noto Sans SC Variable", "PingFang SC", "Microsoft YaHei", sans-serif',
  fontSizeBase100: '14px', fontSizeBase200: '15px', fontSizeBase300: '17px', fontSizeBase400: '19px',
  fontSizeBase500: '22px', fontSizeBase600: '26px', fontSizeHero700: '32px', fontSizeHero800: '40px', fontSizeHero900: '52px', fontSizeHero1000: '64px',
  lineHeightBase100: '22px', lineHeightBase200: '24px', lineHeightBase300: '28px', lineHeightBase400: '30px',
  lineHeightBase500: '34px', lineHeightBase600: '38px', lineHeightHero700: '42px', lineHeightHero800: '50px', lineHeightHero900: '62px', lineHeightHero1000: '74px',
  borderRadiusMedium: '8px', borderRadiusLarge: '16px',
};
export const darkTheme = { ...createDarkTheme(brand), ...common, colorBrandBackground: '#c5ee86', colorBrandBackgroundHover: '#d1f59e', colorBrandBackgroundPressed: '#afd66f', colorNeutralForegroundOnBrand: '#1b2712', colorBrandForeground1: '#c5ee86', colorNeutralBackground1: '#181c19', colorNeutralBackground2: '#202521', colorNeutralForeground1: '#eef2eb' };
export const lightTheme = { ...createLightTheme(brand), ...common, colorBrandBackground: '#3d6828', colorBrandBackgroundHover: '#315821', colorNeutralForegroundOnBrand: '#f5faef', colorBrandForeground1: '#3d6828' };
