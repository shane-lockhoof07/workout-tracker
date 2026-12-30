# Logging drinks from an iPhone's home screen

A small (2x2) widget for the free [Scriptable](https://scriptable.app) app. One tap
logs a drink without opening anything:

| | | |
|---|---|---|
| **Water 1 cup** | | |
| Coffee **8** | **12** | **16** oz |
| **Single** | **Double** | |

Three taps on Water are three cups. The line at the bottom shows the day's water and
caffeine after each tap. The app works out the caffeine, and sends water on to Garmin
Connect within about 15 minutes.

Needs iOS 17 or later and a Scriptable version with widget actions.

## Setup

1. In the workout app: **Account > Devices**, name it "iPhone", **Add device**, and copy
   the token (`wtd_...`). It is shown once, can only log drinks for you, and stops
   working when you remove the device.
2. In Scriptable tap **+**, name the script "Drinks", and paste in
   [`phone-widget.js`](phone-widget.js). Put your own address in the `APP` line.
3. Run it once in Scriptable. It asks for the token, which it keeps in the iPhone's
   keychain, and then for a drink. That logs a real drink.
4. Add the **small** Scriptable widget to the home screen, hold it, **Edit Widget**, and
   choose "Drinks".

The names and drinks on the buttons are in `ROWS`. Any number of `oz` or `ml` works for
water, any half cup up to 10 for drip coffee, and `Espresso single` or `double`.

## Over Tailscale

A widget can't turn Tailscale on. Either turn on **VPN On Demand** in the Tailscale app,
or make a shortcut named "Connect Tailscale" with Tailscale's **Connect** action and a
**Wait** of 2 seconds: running the script in Scriptable uses it when the app can't be
reached.

## What the bottom line says

| It says | Why |
|---|---|
| 16 oz · 95 mg | Logged. The day's totals, as of the last tap. |
| Offline · 1 waiting | The app was out of reach. The drink keeps its time and goes with the next tap, or when iOS refreshes the widget. |
| Add token · 1 waiting | No token, or the app no longer accepts it. Run the script in Scriptable. |
| Not sent · 1 waiting | The app answered with an error. Run the script in Scriptable to read it. |

A drink logged by mistake can be deleted on the Nutrition page, under **Drinks**. The widget's totals
catch up at the next tap.

## How much caffeine

A cup is 8 oz and counts as 95 mg, a shot of espresso as 63 mg (USDA averages).
Set your own on the Nutrition page: the settings button on **Drinks**, then
**Caffeine per drink**. Coffees
already logged keep what they were logged with.
