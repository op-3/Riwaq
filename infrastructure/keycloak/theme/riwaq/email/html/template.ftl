<#-- Tables and inline styles, because mail programs support little else. No remote pictures. -->
<#-- The organization's name, or the brand before one is set. Headings and messages get it as {0}, so wording
     that an administrator changes under Settings can name the organization. -->
<#function org><#local o = msg("riwaqOrganization")><#return (o == "riwaqOrganization")?then(msg("brand"), o)></#function>
<#macro emailLayout>
<#assign organization = msg("riwaqOrganization")>
<!DOCTYPE html>
<html lang="${locale.language}" dir="${(ltr)?then("ltr", "rtl")}">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="color-scheme" content="light"></head>
<body style="margin:0;background:#f0f0f1;color:#1e1e20;font:400 15px/24px 'Readex Pro','Segoe UI',Tahoma,Arial,sans-serif">
  <table role="presentation" width="100%" cellpadding="0" cellspacing="0" dir="${(ltr)?then("ltr", "rtl")}"><tr><td align="center" style="padding:32px 16px">
    <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:520px;background:#ffffff;border-radius:20px">
      <tr><td style="height:8px;background:#b5a9e8;border-radius:20px 20px 0 0;font-size:0">&nbsp;</td></tr>
      <tr><td style="padding:28px 32px 32px;text-align:${(ltr)?then("left", "right")}">
        <p style="margin:0 0 24px;font-size:18px">${msg("brand")}<#if organization != "riwaqOrganization"><span style="color:#62626a"> · <bdi>${organization}</bdi></span></#if></p>
        <#nested>
      </td></tr>
    </table>
  </td></tr></table>
</body>
</html>
</#macro>

<#macro action title text button>
  <h1 style="margin:0 0 8px;font-size:24px;line-height:32px;font-weight:400">${title}</h1>
  <p style="margin:0 0 24px;white-space:pre-line">${text}</p>
  <p style="margin:0 0 24px"><a href="${link}" style="display:inline-block;padding:10px 24px;border-radius:999px;background:#1e1e20;color:#ffffff;font-weight:500;text-decoration:none">${button}</a></p>
  <p style="margin:0 0 4px;color:#62626a;font-size:13px;line-height:20px">${msg("worksFor", linkExpirationFormatter(linkExpiration))}</p>
  <p style="margin:0 0 20px;color:#62626a;font-size:13px;line-height:20px">${msg("ignore")}</p>
  <p style="margin:0;color:#62626a;font-size:12px;line-height:18px">${msg("orCopy")}<br><span dir="ltr" style="word-break:break-all">${link}</span></p>
</#macro>
