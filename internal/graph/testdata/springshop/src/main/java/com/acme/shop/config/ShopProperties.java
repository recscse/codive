package com.acme.shop.config;

import org.springframework.boot.context.properties.ConfigurationProperties;

@ConfigurationProperties(prefix = "shop.orders")
public class ShopProperties {

    private int maxItems;
    private String defaultCurrency;
    private boolean expressShipping;
}
