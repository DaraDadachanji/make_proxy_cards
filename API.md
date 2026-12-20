# MakePlayingCards builder protocol

Recorded on 2026-12-18 by running mpc-autofill's `AutofillDriver` (commit 82a74eab) behind mitmproxy.
This is an undocumented ASP.NET WebForms site, not a public API, so it can change without notice.

All paths are on `https://www.makeplayingcards.com` unless a host is given. `ssid` identifies the project.
State lives server side, keyed by the `ASP.NET_SessionId` cookie plus `ssid`.

"Postback" means: GET the page, take every form field as sent (including `__VIEWSTATE` and the large
`hdParameter` JSON), set `__EVENTTARGET`, change only the fields listed, and POST to the same URL.
AJAX bodies are `name=escape(value)` pairs (JavaScript `escape`), answered with `<Value><![CDATA[...]]></Value>`.

## 1. Create the project

| Request | Notes |
| --- | --- |
| `GET /design/custom-blank-card.html` | product ID (`hidd_itemid`), card stock codes (`dro_paper_type`), brackets (`dro_choosesize`) |
| `GET /products/pro_item_process_flow.aspx?itemid&packid=PB_043&attachno=<stock>&pcs=<bracket>&qty=1[&producteffectno=EF_055]&processno=PPR_0009` | `EF_055` is foil. Redirects end at `.../dn_playingcards_front_dynamic.aspx?ssid=...` |

## 2. For each face (front, then back)

| Step | Request | Fields changed / sent |
| --- | --- | --- |
| Design count | postback `dn_playingcards_mode_n{f,b}.aspx?ssid` (`btn_next_step`); URL is in `hdParameter.ChangeDesignCount.Url` | `hidd_totalcount`, `hidd_design_count` (1 = same back on all cards), `hidd_mode=ImageText`; front also `hidd_material_no`, `hidd_packing_no`, `txt_card_number`, `dro_total_count` |
| Duplicate check | `POST https://cd2.makeplayingcards.com/uploader/ck_product.ashx` | `co=<SHA-1 of file, uppercase hex>`. Empty = not uploaded, else image JSON. **Requires a `Referer` from the main site** |
| Server time | `GET /api/common/getdatetime.ashx` | |
| Upload | `POST /uploader/up_product.aspx` (multipart) | `fileData`, `un`, `layer`, `st` (server time with `/` in the date), `pt`, `ip` (may be empty). Image JSON is in `hidd_image_info` of the response |
| Register | postback `/design/dn_update_transition_data.aspx?ssid` (`btn_updateTransitionData`) | `hiddLayer`, `hidd_image_list=[<image JSON>]`, `hidd_allowRepeatUpload=Y` |
| Place in slot | `POST /design/dn_product_analysis_photo.aspx?ssid` | `photoindex` (slot), `width`, `height`, `dpi`, `source` (image JSON), `productCode`, `designCode`, `face`, `auto=Y`, `scale=1`, `sortNo=0`, `applyMask=N`, `pix=0`, `filter=`. Returns `CropInfo` |
| Keep layout | `POST /design/dn_keep_transition_data.aspx?ssid` | `<face>CropInfo` (one `[CropInfo]` per design), `<face>ImageList`, `<face>DesignModePage`, `expand=null`, `mapinfo=[]` |
| Next | postback `dn_playingcards_<face>_dynamic.aspx?ssid` (`btn_next_step`) | 302 to the text editor |
| No text | `dn_keep_transition_data.aspx?ssid` | `<face>TextInfo` = `U+25C7` repeated (designs - 1) times |
| Next | postback `dn_texteditor_<face>.aspx?ssid` (`btn_next_step`) | 302 to the back design page, or to the preview |

## 3. Save

`POST /design/dn_project_save.aspx?ssid` with `&name=<escaped name, max 32 chars>` returns `SUCCESS`,
or `LOGIN` when the session is not signed in.

## Not covered

Sign-in, continuing or appending to a saved project, the PrinterStudio sites, cart and checkout.
